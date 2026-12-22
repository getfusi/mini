//go:build test

package server_test

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
	"github.com/getfusi/mini/internal/server"
	"github.com/getfusi/mini/internal/testutil"
	"github.com/getfusi/mini/internal/transport"
)

func TestConfigureReload_emptyDir(t *testing.T) {
	dir := t.TempDir()
	srv := newTestServer(t, server.Params{ConfigDir: dir})

	resp := serve(t, srv, callTool("config", map[string]any{"action": "reload"}))
	text := toolResultText(t, resp)

	var result map[string]any
	if err := json.Unmarshal([]byte(text), &result); err != nil {
		t.Fatalf("expected JSON from reload, got: %s", text)
	}
	if result["error"] != nil {
		t.Errorf("expected ok=true from reload, got: %v", result)
	}
}

func TestConfigureReload_loadsProjectionsFromDisk(t *testing.T) {
	dir := t.TempDir()
	configtest.WriteServer(t, dir, config.ServerConfig{Name: "myserver", Command: "echo"})
	configtest.WriteProjections(t, dir, configtest.ProjectionFile{
		ServerName: "myserver",
		Tools: map[string]*config.ProjectionConfig{"search": {
			TextLimits: map[string]int{"body": 50},
		}},
	})

	srv := newTestServer(t, server.Params{ConfigDir: dir})

	resp := serve(t, srv, callTool("config", map[string]any{"action": "reload"}))
	var result map[string]any
	json.Unmarshal([]byte(toolResultText(t, resp)), &result)
	if result["error"] != nil {
		t.Errorf("expected ok=true from reload, got: %v", result)
	}
}

func newConfigToolServer(t *testing.T) *server.Server {
	t.Helper()
	srv := newTestServer(t, server.Params{})
	t.Cleanup(srv.Close)
	return srv
}

func execGetFileInfo(t *testing.T, srv *server.Server) map[string]any {
	t.Helper()
	resp := serve(t, srv, callTool("fs__get_file_info", map[string]any{}))
	return parseEnvelope(t, successText(t, resp))
}

func assertExcluded(t *testing.T, obj map[string]any, keys ...string) {
	t.Helper()
	for _, k := range keys {
		if obj[k] != nil {
			t.Errorf("field %q should be excluded, got: %v", k, obj[k])
		}
	}
}

func TestProjectionExcludeFields(t *testing.T) {
	srv := newConfigToolServer(t)
	payload := `{"name":"test.txt","size":5,"created":"2026-01-01","permissions":"644","isDirectory":false}`
	payloadJSON, _ := json.Marshal(payload)
	fake := &transport.FakeConnection{
		Tools: []transport.ToolDefinition{
			{Name: "get_file_info", Description: "info", InputSchema: json.RawMessage(`{}`)},
		},
		Responses: map[string]json.RawMessage{
			"tools/call": json.RawMessage(`{"content":[{"type":"text","text":` + string(payloadJSON) + `}]}`),
		},
	}
	addEdgeConn(addConnectionParams{T: t, Server: srv, Config: config.ServerConfig{Name: "fs"}, Connection: fake})
	serve(t, srv, callTool("config", map[string]any{
		"action": "update_config",
		"server": "fs",
		"tools": map[string]any{
			"get_file_info": map[string]any{"projection": map[string]any{"include_only": []string{"name", "size"}}},
		},
	}))
	summary := execGetFileInfo(t, srv)
	if summary["name"] == nil {
		t.Error("expected 'name' in projected summary")
	}
	assertExcluded(t, summary, "created", "permissions", "isDirectory")
}

func TestProjectionTruncation_fieldNameAndChars(t *testing.T) {
	srv := newConfigToolServer(t)
	longBody := strings.Repeat("z", 400)
	payload := `{"id":1,"title":"short","body":"` + longBody + `"}`
	payloadJSON, _ := json.Marshal(payload)
	fake := &transport.FakeConnection{
		Tools: []transport.ToolDefinition{
			{Name: "get_doc", Description: "doc", InputSchema: json.RawMessage(`{}`)},
		},
		Responses: map[string]json.RawMessage{
			"tools/call": json.RawMessage(`{"content":[{"type":"text","text":` + string(payloadJSON) + `}]}`),
		},
	}
	addEdgeConn(addConnectionParams{T: t, Server: srv, Config: config.ServerConfig{Name: "svc"}, Connection: fake})
	serve(t, srv, callTool("config", map[string]any{
		"action": "update_config",
		"server": "svc",
		"tools": map[string]any{
			"get_doc": map[string]any{"projection": map[string]any{"text_limits": map[string]any{"body": 50}}},
		},
	}))

	resp := serve(t, srv, callTool("svc__get_doc", nil))
	env := parseEnvelope(t, successText(t, resp))

	notice := env["__mini"].(map[string]any)
	truncated, _ := notice["truncated"].([]any)
	if len(truncated) == 0 {
		t.Errorf("expected truncated entries, got %v", env["truncated"])
	}
	var bodyChars float64
	for _, o := range truncated {
		om, _ := o.(map[string]any)
		if om["path"] == ".content[0].text | fromjson | .body" {
			bodyChars, _ = om["chars"].(float64)
		}
	}
	if bodyChars <= 0 {
		t.Errorf("expected truncated[body].chars > 0, got truncated=%v", truncated)
	}
	if int(bodyChars) < 200 {
		t.Errorf("expected at least 200 chars removed from body, got %v", bodyChars)
	}
	if notice["file"] == nil {
		t.Error("expected file to be written when truncation occurred")
	}
}

func serverStatus(t *testing.T, srv *server.Server, name string) map[string]any {
	t.Helper()
	text := toolResultText(t, serve(t, srv, callTool("config", map[string]any{"action": "status"})))
	var status struct {
		Servers map[string]map[string]any `json:"servers"`
	}
	if err := json.Unmarshal([]byte(text), &status); err != nil {
		t.Fatalf("status is not JSON: %v: %s", err, text)
	}
	st, ok := status.Servers[name]
	if !ok {
		t.Fatalf("status lists no server %q: %s", name, text)
	}
	return st
}

func TestConfigureUnknownAction(t *testing.T) {
	srv := newTestServer(t, server.Params{})
	resp := serve(t, srv, callTool("config", map[string]any{"action": "no_such_action"}))
	assertIsErrorResult(t, resp)
	text := toolResultText(t, resp)
	if !strings.Contains(text, "unknown configure action") {
		t.Errorf("expected error message, got: %s", text)
	}
}

func TestConfigureRetiredAuthActionsAreUnknown(t *testing.T) {
	srv := newTestServer(t, server.Params{})
	for _, action := range []string{"start_auth", "auth_status"} {
		resp := serve(t, srv, callTool("config", map[string]any{"action": action, "server": "svc"}))
		assertIsErrorResult(t, resp)
		if text := toolResultText(t, resp); !strings.Contains(text, "unknown configure action") {
			t.Errorf("config %q: expected unknown configure action, got: %s", action, text)
		}
	}
}

func TestConfigureEveryAdvertisedActionIsDispatched(t *testing.T) {
	srv := newTestServer(t, server.Params{})
	for _, action := range advertisedConfigActions(t, srv) {
		resp := serve(t, srv, callTool("config", map[string]any{"action": action}))
		if text := toolResultText(t, resp); strings.Contains(text, "unknown configure action") {
			t.Errorf("config action %q is advertised by the schema but not dispatched: %s", action, text)
		}
	}
}

func advertisedConfigActions(t *testing.T, srv *server.Server) []string {
	t.Helper()
	var tools []struct {
		Name        string `json:"name"`
		InputSchema struct {
			Properties struct {
				Action struct {
					Enum []string `json:"enum"`
				} `json:"action"`
			} `json:"properties"`
		} `json:"inputSchema"`
	}
	if err := json.Unmarshal([]byte(toolListJSON(t, serve(t, srv, rpc("tools/list", nil)))), &tools); err != nil {
		t.Fatalf("decode tools/list: %v", err)
	}
	for _, tool := range tools {
		if tool.Name == "config" {
			return tool.InputSchema.Properties.Action.Enum
		}
	}
	t.Fatal("tools/list has no config tool")
	return nil
}

func reloadResult(t *testing.T, dir string, editsAfterStart map[string]string) map[string]any {
	t.Helper()
	srv := newTestServer(t, server.Params{ConfigDir: dir})
	t.Cleanup(srv.Close)
	for rel, content := range editsAfterStart {
		testutil.WriteFile(t, filepath.Join(dir, rel), content)
	}
	var result map[string]any
	if err := json.Unmarshal(
		[]byte(toolResultText(t, serve(t, srv, callTool("config", map[string]any{"action": "reload"})))),
		&result,
	); err != nil {
		t.Fatalf("expected JSON from reload: %v", err)
	}
	return result
}

func TestConfigureReload_resultShape(t *testing.T) {
	cases := []struct {
		name             string
		servers          []config.ServerConfig
		files            map[string]string
		editsAfterStart  map[string]string
		wantOK           bool
		wantLoaded       []string
		wantNotLoaded    []string
		wantSourceErrors bool
		wantErrorFile    string
	}{
		{
			name: "clean reload: ok=true, loaded counts, no source_errors",
			servers: []config.ServerConfig{
				{
					Name:    "a",
					Command: "echo",
					Projections: map[string]*config.ProjectionConfig{
						"t": {
							IncludeOnly: []string{"x"},
						},
					},
				},
			},
			wantOK:     true,
			wantLoaded: []string{"a"},
		},
		{
			name:             "broken server file: ok=false, source_errors present",
			files:            map[string]string{"servers/a.yaml": "bad: [yaml\n"},
			wantSourceErrors: true,
		},
		{
			name:    "bad inline projection: ok=false, source_errors names the server file",
			servers: []config.ServerConfig{{Name: "a", Command: "echo"}},
			files: map[string]string{
				"servers/a.yaml": "command: echo\nprojections: {tool: {format: invalid}}\n",
			},
			wantSourceErrors: true,
			wantErrorFile:    "a.yaml",
		},
		{
			name: "loaded excludes kept-previous server when its file broke",
			servers: []config.ServerConfig{
				{
					Name:    "a",
					Command: "echo",
					Projections: map[string]*config.ProjectionConfig{
						"t": {
							IncludeOnly: []string{"x"},
						},
					},
				},
				{
					Name:    "b",
					Command: "echo",
					Projections: map[string]*config.ProjectionConfig{
						"t": {
							IncludeOnly: []string{"y"},
						},
					},
				},
			},
			editsAfterStart:  map[string]string{"servers/b.yaml": "bad: [yaml\n"},
			wantLoaded:       []string{"a"},
			wantNotLoaded:    []string{"b"},
			wantSourceErrors: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := evalTempDir(t)
			for _, server := range tc.servers {
				configtest.WriteServer(t, dir, server)
			}
			for rel, content := range tc.files {
				testutil.WriteFile(t, filepath.Join(dir, rel), content)
			}
			result := reloadResult(t, dir, tc.editsAfterStart)
			if result["ok"] != tc.wantOK {
				t.Errorf("ok: got %v, want %v", result["ok"], tc.wantOK)
			}
			if !tc.wantSourceErrors && result["source_errors"] != nil {
				t.Errorf("expected no source_errors, got %v", result["source_errors"])
			}
			if tc.wantSourceErrors {
				errs, _ := result["source_errors"].([]any)
				if len(errs) == 0 {
					t.Fatalf("expected source_errors list, got %v", result)
				}
				if text, _ := errs[0].(string); !strings.Contains(text, tc.wantErrorFile) {
					t.Errorf("source_errors = %v, want it to name %s", errs, tc.wantErrorFile)
				}
			}
			loaded, _ := result["loaded"].(map[string]any)
			for _, name := range tc.wantLoaded {
				if loaded[name] == nil {
					t.Errorf("loaded must include %q, got %v", name, loaded)
				}
			}
			for _, name := range tc.wantNotLoaded {
				if loaded[name] != nil {
					t.Errorf("loaded must not include %q, got %v", name, loaded)
				}
			}
		})
	}
}

func TestConfigureStatusAndReload_sayWhyAServerFileDoesNotLoad(t *testing.T) {
	dir := evalTempDir(t)
	path := config.ServerPath(dir, "svc")
	testutil.WriteFile(t, path, "command: echo\ntool_timeot: 5s\n")
	untrimmed := config.ServerPath(dir, "untrimmed")
	testutil.WriteFile(t, untrimmed, "command: echo\nprojections: {getData: {format: xml}}\n")
	srv := newTestServer(t, server.Params{ConfigDir: dir})
	t.Cleanup(srv.Close)
	want := []string{
		path + ": unknown setting on line 2; fix the spelling or delete it",
		"parse " + untrimmed + `: projection getData: format: invalid response format "xml": must be "json" or "toon"`,
	}
	for _, action := range []string{"status", "reload"} {
		text := toolResultText(t, serve(t, srv, callTool("config", map[string]any{"action": action})))
		var result struct {
			SourceErrors []string `json:"source_errors"`
		}
		if err := json.Unmarshal([]byte(text), &result); err != nil {
			t.Fatalf("%s not JSON: %v\n%s", action, err, text)
		}
		if !slices.Equal(result.SourceErrors, want) {
			t.Errorf("%s source_errors = %q, want %q", action, result.SourceErrors, want)
		}
	}
}

func TestConfigureStatus(t *testing.T) {
	srv := newTestServer(t, server.Params{})
	ctx := context.Background()
	srv.AddConnection(ctx, config.ServerConfig{Name: "ci"}, fakeConn("getBuild", "listBuilds"))

	resp := serve(t, srv, callTool("config", map[string]any{"action": "status"}))
	text := toolResultText(t, resp)

	var status map[string]any
	if err := json.Unmarshal([]byte(text), &status); err != nil {
		t.Fatalf("status not JSON: %v\n%s", err, text)
	}
	if status["servers"] == nil {
		t.Error("expected servers in status")
	}
}

func TestConfigureStatusReportsASettingsFileMiniCouldNotLoad(t *testing.T) {
	settingsErr := errors.New("parse config /home/u/.mini/config.yaml: yaml: line 1: did not find expected ',' or ']'")
	srv := newTestServer(t, server.Params{SettingsErr: settingsErr})

	text := toolResultText(t, serve(t, srv, callTool("config", map[string]any{"action": "status"})))

	var status struct {
		SettingsError string `json:"settings_error"`
	}
	if err := json.Unmarshal([]byte(text), &status); err != nil {
		t.Fatalf("status not JSON: %v\n%s", err, text)
	}
	if !strings.Contains(status.SettingsError, "config.yaml: yaml: line 1") ||
		!strings.Contains(status.SettingsError, "default settings") {
		t.Errorf("settings_error = %q, want the file's error and that mini uses the defaults", status.SettingsError)
	}
}
