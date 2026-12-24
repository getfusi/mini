//go:build test

package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/daemon"
	"github.com/getfusi/mini/internal/invoke"
	"github.com/getfusi/mini/internal/testutil"
	"github.com/getfusi/mini/internal/transport"
)

func startFakeMini(t *testing.T, serve http.HandlerFunc) (configDir string) {
	t.Helper()
	configDir = testutil.ShortTempDir(t)
	if _, err := daemon.WriteToken(configDir); err != nil {
		t.Fatal(err)
	}
	testutil.StartUnixServer(t, daemon.SocketPath(configDir), func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			serve(w, r)
		}
	})
	return configDir
}

func TestConnectThroughDaemon_aServerThatNeedsItsOwnConnectionIsNeverSentToMini(t *testing.T) {
	for name, tc := range map[string]struct {
		server   config.ServerConfig
		noDaemon bool
		want     error
	}{
		"--no-daemon":    {noDaemon: true, want: errConnectDirectly},
		"per session":    {server: config.ServerConfig{SessionMode: config.SessionModePerSession}, want: errConnectDirectly},
		"disabled":       {server: config.ServerConfig{Enabled: new(false)}, want: errConnectDirectly},
		"unset variable": {server: config.ServerConfig{UnsetEnv: errors.New("missing")}, want: errConnectDirectly},
		"untrusted command": {
			server: config.ServerConfig{AgentAdded: true}, want: invoke.ErrAgentCommandNotAllowed,
		},
	} {
		t.Run(name, func(t *testing.T) {
			configDir := startFakeMini(t, func(_ http.ResponseWriter, r *http.Request) {
				t.Errorf("sent %s to mini", r.URL.Path)
			})
			tc.server.Name, tc.server.Command = "svc", "svc-mcp"
			_, err := connectThroughDaemon(t.Context(), daemonConnectParams{
				noDaemon: tc.noDaemon,
				DialParams: invoke.DialParams{
					Config: config.DefaultConfig(), ConfigDir: configDir, Server: tc.server,
				},
			})
			if !errors.Is(err, tc.want) {
				t.Errorf("error = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestConnectThroughDaemon_settingsHashFollowsThePrivateAddressPolicy(t *testing.T) {
	var sent daemon.ServerToolRequest
	configDir := startFakeMini(t, func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&sent); err != nil {
			t.Error(err)
		}
		w.Write([]byte(`[]`))
	})
	server := config.ServerConfig{
		Name: "svc", Transport: config.TransportHTTP, URL: "https://mcp.example.com", AgentAdded: true,
	}
	for _, allowPrivate := range []bool{false, true} {
		cfg := config.DefaultConfig()
		cfg.DangerousAllowPrivateURLs = allowPrivate
		want, err := server.ConnectionHash(!allowPrivate)
		if err != nil {
			t.Fatal(err)
		}
		_, _, err = openAndListTools(t.Context(), daemonConnectParams{
			DialParams: invoke.DialParams{Config: cfg, ConfigDir: configDir, Server: server},
		})
		if err != nil || sent.SettingsHash != want {
			t.Errorf("private addresses allowed = %v: sent hash %q (%v), want %q",
				allowPrivate, sent.SettingsHash, err, want)
		}
	}
}

func TestOpenForCall_aStartThatFailsInMiniIsReportedNotRetriedDirectly(t *testing.T) {
	configDir := startFakeMini(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		w.Write([]byte(`{"message":"svc printed a stack trace and exited"}`))
	})
	_, err := openForCall(t.Context(), daemonConnectParams{
		DialParams: invoke.DialParams{
			Config: config.DefaultConfig(), ConfigDir: configDir,
			Server: config.ServerConfig{Name: "svc", Command: "/nonexistent/svc-mcp"},
		},
	})
	if err == nil || err.Error() != "svc printed a stack trace and exited" {
		t.Fatalf("error = %v, want mini's own, not one from starting a second copy", err)
	}
}

type cliMock struct {
	t     *testing.T
	mode  string
	tools string
	calls atomic.Int32
}

func (m *cliMock) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == daemon.ServerPreparePath && m.mode == "old":
		w.WriteHeader(404)
		return
	case r.URL.Path == daemon.ServerPreparePath:
		return
	case r.URL.Path == daemon.ServerToolsPath:
		m.answerListing(w)
		return
	}
	m.calls.Add(1)
	body, err := io.ReadAll(r.Body)
	if err != nil || !strings.Contains(string(body), "9007199254740993") {
		m.t.Error("arguments changed", string(body), err)
	}
	switch m.mode {
	case "conflict":
		w.WriteHeader(409)
	case "lost":
		dropCLIAnswer(w)
	case "rejected":
		w.WriteHeader(422)
		w.Write([]byte(`{"message":"unknown tool","rpc_code":-32602}`))
	default:
		w.Write([]byte(`{"content":[],"isError":true}`))
	}
}

func (m *cliMock) answerListing(w http.ResponseWriter) {
	if m.tools == "" {
		w.WriteHeader(422)
		w.Write([]byte(`{"message":"listing failed"}`))
		return
	}
	w.Write([]byte(m.tools))
}

func dropCLIAnswer(w http.ResponseWriter) {
	h, ok := w.(http.Hijacker)
	if !ok {
		return
	}
	c, _, err := h.Hijack()
	if err == nil {
		c.Close()
	}
}

func TestDaemonConn_commitsOnceAndClassifiesLostAnswers(t *testing.T) {
	for _, mode := range []string{"old", "conflict", "lost", "rejected", "success"} {
		t.Run(mode, func(t *testing.T) {
			mock := &cliMock{t: t, mode: mode}
			conn := &daemonConn{socket: daemon.SocketPath(startFakeMini(t, mock.ServeHTTP))}
			_, err := conn.ask(t.Context(), daemon.ServerPreparePath)
			if mode == "old" {
				if !errors.Is(err, errConnectDirectly) || mock.calls.Load() != 0 {
					t.Fatal("old mini didn't decline", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			raw, err := conn.Call(
				t.Context(),
				"tools/call",
				json.RawMessage(`{"name":"op","arguments":{"id":9007199254740993}}`),
			)
			mock.checkAnswer(raw, err)
		})
	}
}

func (m *cliMock) checkAnswer(raw json.RawMessage, err error) {
	t := m.t
	t.Helper()
	if m.calls.Load() != 1 {
		t.Fatal("dispatch count", m.calls.Load())
	}
	var rejected *transport.RPCError
	switch m.mode {
	case "success":
		if err != nil || string(raw) != `{"content":[],"isError":true}` {
			t.Fatal(string(raw), err)
		}
	case "rejected":
		if !errors.As(err, &rejected) || rejected.Code != rpcInvalidParams {
			t.Fatalf("error = %#v, want the server's code, which `mini call` needs to say there is no such tool", err)
		}
	case "conflict":
		testutil.ErrorContains(t, err, "mini didn't send the call; try again")
	case "lost":
		testutil.ErrorContains(
			t, err, "lost mini before it answered; the call may have run, so check before you repeat it",
		)
	}
}

func TestCallTool_aRejectedCallThroughMini_saysNoSuchToolOnlyWhenTheServerLacksIt(t *testing.T) {
	const noTool = "mini: svc has no tool op; `mini ls svc` lists its tools\n"
	for name, tc := range map[string]struct{ tools, want string }{
		"the server has it":   {tools: `[{"name":"op"}]`},
		"the server lacks it": {tools: `[{"name":"other"}]`, want: noTool},
		"the listing fails":   {},
	} {
		t.Run(name, func(t *testing.T) {
			mock := &cliMock{t: t, mode: "rejected", tools: tc.tools}
			configDir := startFakeMini(t, mock.ServeHTTP)
			conn := &daemonConn{socket: daemon.SocketPath(configDir)}
			var err error
			stderr := testutil.CaptureStderr(t, func() {
				err = callTool(t.Context(), conn, callContext{
					cfg: config.DefaultConfig(), sc: &config.ServerConfig{Name: "svc"}, configDir: configDir,
					serverName: "svc", toolName: "op", params: map[string]any{"id": json.Number("9007199254740993")},
					clock: clock.System(),
				})
			})
			if stderr != tc.want {
				t.Errorf("stderr = %q, want %q", stderr, tc.want)
			}
			if err == nil || err.Error() != "unknown tool" || mock.calls.Load() != 1 {
				t.Errorf("error = %v after %d calls, want the call's own error after one", err, mock.calls.Load())
			}
		})
	}
}

func TestDaemonConn_failedDialAfterPreparation(t *testing.T) {
	c := &daemonConn{socket: daemon.SocketPath(testutil.ShortTempDir(t))}
	_, err := c.Call(t.Context(), "tools/call", json.RawMessage(`{"name":"op"}`))
	if err == nil || err.Error() != "mini didn't send the call; try again" {
		t.Fatal(err)
	}
}

func TestDaemonConn_aCancelledCallIsReportedAsCancelled(t *testing.T) {
	entered := make(chan struct{})
	configDir := startFakeMini(t, func(_ http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body) // the server notices a disconnect only once the body is read
		close(entered)
		<-r.Context().Done()
	})
	conn := &daemonConn{socket: daemon.SocketPath(configDir)}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	called := testutil.RunInBackground(func() error {
		_, err := conn.Call(ctx, "tools/call", json.RawMessage(`{"name":"op"}`))
		return err
	})
	testutil.WaitForReceive(t, entered, "the call to reach mini")
	cancel()
	if err := testutil.WaitForReceive(t, called, "the cancelled call"); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want the cancellation", err)
	}
}

func TestListNoDaemonRequiresServer(t *testing.T) {
	err := runList(listParams{NoDaemon: true}, nil)
	if err == nil || !strings.Contains(err.Error(), "--no-daemon requires a server name") {
		t.Fatalf("missing server error = %v", err)
	}
}
