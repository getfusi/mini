//go:build integration

package integration_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
	"github.com/getfusi/mini/internal/mcptest"
	"github.com/getfusi/mini/internal/testutil"
)

func TestIntegrationCLICall_runningMiniMatchesNoDaemon(t *testing.T) {
	cfg := shortConfigDir(t)
	fixtures := mockFixtureDir(
		t,
		map[string]string{
			"get_item":  `{"id":9007199254740993,"body":"hidden"}`,
			"fail_tool": `{"__mcp_error":"failed"}`,
		},
	)
	writeFakeServer(t, cfg, fakeServerParams{ServerName: "svc", Fixtures: fixtures})
	startDaemon(t, cfg)
	for _, args := range [][]string{
		{"call", "svc", "get_item"},
		{"call", "svc", "get_item", "--raw"},
		{"call", "svc", "get_item", "--projection", `{"exclude":["body"]}`},
		{"call", "svc", "fail_tool"},
		{"call", "svc", "unknown"},
	} {
		assertSharedCallMatchesNoDaemon(t, cfg, args)
	}
}

func assertSharedCallMatchesNoDaemon(t *testing.T, cfg string, args []string) {
	t.Helper()
	out, stderr, code := runCLI(t, cfg, args...)
	noDaemonArgs := append(append([]string{}, args...), "--no-daemon")
	wantOut, wantErr, wantCode := runCLI(t, cfg, noDaemonArgs...)
	if normalizeCallFile(out) != normalizeCallFile(wantOut) || stderr != wantErr || code != wantCode {
		t.Fatalf("%v: shared (%s,%s,%d), direct (%s,%s,%d)", args, out, stderr, code, wantOut, wantErr, wantCode)
	}
}

func normalizeCallFile(out string) string {
	var value map[string]json.RawMessage
	if json.Unmarshal([]byte(out), &value) != nil {
		return out
	}
	if file, ok := value["file"]; ok && len(file) > 0 && string(file) != "null" {
		value["file"] = json.RawMessage(`"stored"`)
	}
	raw, _ := json.Marshal(value)
	return string(raw)
}

func TestIntegrationCLICall_throughMiniRunsTheServerInTheCallersFolderAndKeepsIt(t *testing.T) {
	cfg, folder := shortConfigDir(t), t.TempDir()
	server := serverLoggingCallsInItsFolder(t)
	configtest.WriteServer(t, cfg, server)
	startDaemon(t, cfg)
	if _, stderr, code := runCLIIn(t, cliFolders{Config: cfg, Working: folder}, "call", "svc", "get_item"); code != 0 {
		t.Fatalf("call from another folder: %d %s", code, stderr)
	}
	requireCallsServedIn(t, folder, 1)
	waitForProcesses(t, server, 2)
}

func TestIntegrationCLI_directStartsOwnProcess(t *testing.T) {
	cfg := shortConfigDir(t)
	fixtures := mockFixtureDir(t, map[string]string{"get_item": `{"ok":true}`})
	script, starts := filepath.Join(t.TempDir(), "upstream"), filepath.Join(t.TempDir(), "starts")
	testutil.WriteFile(
		t, script,
		"#!/bin/sh\nprintf 'start\\n' >> '"+starts+"'\nexec '"+fakemcpBin+"' --fixtures '"+fixtures+"'\n",
	)
	if err := os.Chmod(script, 0o700); err != nil {
		t.Fatal(err)
	}
	configtest.WriteConfig(t, cfg, &config.Config{DisableLoginBrowserOpen: true})
	configtest.WriteServer(t, cfg, config.ServerConfig{Name: "svc", Command: script})
	startDaemon(t, cfg)
	for _, args := range [][]string{{"call", "svc", "get_item"}, {"ls", "svc"}, {"ls", "svc", "get_item"}} {
		before := string(testutil.ReadFile(t, starts))
		if _, stderr, code := runCLI(t, cfg, args...); code != 0 {
			t.Fatalf("%v: %d %s", args, code, stderr)
		}
		if got := string(testutil.ReadFile(t, starts)); got != before {
			t.Fatalf("%v started a process through mini", args)
		}
		if _, stderr, code := runCLI(t, cfg, append(args, "--no-daemon")...); code != 0 {
			t.Fatalf("direct %v: %d %s", args, code, stderr)
		}
		if got := string(testutil.ReadFile(t, starts)); got != before+"start\n" {
			t.Fatalf("direct %v starts = %q, before %q", args, got, before)
		}
	}
}

func TestIntegrationCLICall_runningMiniHTTPFailuresMatchNoDaemon(t *testing.T) {
	call, ls := []string{"call", "svc", "get_item"}, []string{"ls", "svc"}
	for name, tc := range map[string]struct {
		mode string
		args []string
	}{
		"call, down": {"down", call}, "ls, down": {"down", ls}, "call, modern403": {"modern403", call},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := shortConfigDir(t)
			upstream := newFakeHTTPMCP(t, nil).srv
			if tc.mode == "modern403" {
				upstream.Close()
				upstream = modernRefusingServer(t)
			}
			configtest.WriteConfig(t, cfg, &config.Config{DisableLoginBrowserOpen: true})
			writeHTTPServer(t, cfg, httpServerParams{ServerName: "svc", URL: upstream.URL})
			startDaemon(t, cfg)
			if tc.mode == "down" {
				upstream.Close()
			}
			assertSharedCallMatchesNoDaemon(t, cfg, tc.args)
		})
	}
}

func TestIntegrationCLI_aToolAddedAfterMiniConnected_matchesNoDaemon(t *testing.T) {
	var added atomic.Bool
	upstream := mcptest.NewHTTP(t, mcptest.Upstream{Methods: map[string]mcptest.Method{
		"tools/list": func(mcptest.Request) mcptest.Reply {
			tools := []mcptest.Tool{{Name: "get_item", InputSchema: json.RawMessage(`{"type":"object"}`)}}
			if added.Load() {
				tools = append(tools, mcptest.Tool{Name: "new_tool", InputSchema: json.RawMessage(`{"type":"object"}`)})
			}
			return mcptest.Reply{Result: map[string]any{"tools": tools}}
		},
		"tools/call": func(mcptest.Request) mcptest.Reply {
			return mcptest.Reply{Error: &mcptest.Error{Code: -32602, Message: "bad arguments"}}
		},
	}})
	cfg := shortConfigDir(t)
	configtest.WriteConfig(t, cfg, &config.Config{DisableLoginBrowserOpen: true})
	writeHTTPServer(t, cfg, httpServerParams{ServerName: "svc", URL: upstream.URL})
	startDaemon(t, cfg)
	added.Store(true)
	for _, args := range [][]string{
		{"ls", "svc"}, {"ls", "svc", "new_tool"}, {"call", "svc", "new_tool"}, {"call", "svc", "missing"},
	} {
		assertSharedCallMatchesNoDaemon(t, cfg, args)
	}
}

func modernRefusingServer(t *testing.T) *mcptest.Server {
	return mcptest.NewHTTP(t, mcptest.Upstream{
		Tools: []mcptest.Tool{{Name: "get_item"}},
		Methods: map[string]mcptest.Method{
			"server/discover": func(mcptest.Request) mcptest.Reply {
				return mcptest.Reply{Result: map[string]any{
					"resultType": "complete", "supportedVersions": []string{"2026-07-28"},
					"capabilities": map[string]any{"tools": map[string]any{}},
				}}
			},
			"tools/call": func(req mcptest.Request) mcptest.Reply {
				if req.Header.Get("MCP-Protocol-Version") != "2026-07-28" {
					t.Error("call did not negotiate modern protocol")
				}
				return mcptest.Reply{Status: 403}
			},
		},
	})
}
