//go:build integration

package integration_test

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
)

func TestIntegrationError_upstreamRPCError(t *testing.T) {
	t.Parallel()
	client := faultServer(t,
		faultClientParams{
			Fixtures: map[string]string{"get_item": `{"id":1}`},

			Fault: map[string]any{
				"tool":    "get_item",
				"method":  "tools/call",
				"type":    "rpc_error",
				"message": "upstream exploded",
			},

			ToolTimeout: "",
		})

	e := client.execResult("svc", "get_item", nil)
	if !e.IsError {
		t.Error("rpc_error fault should produce ok=false in envelope")
	}
}

func TestIntegrationError_toolTimeout(t *testing.T) {
	t.Parallel()
	client := faultServer(t,
		faultClientParams{
			Fixtures: map[string]string{"get_item": `{"id":1}`},

			Fault: map[string]any{"tool": "get_item", "method": "tools/call", "type": "delay", "delay_ms": 2000},

			ToolTimeout: "300ms",
		})

	e := client.execResult("svc", "get_item", nil)
	if !e.IsError {
		t.Error("timed-out tool should produce ok=false in envelope")
	}
}

func TestIntegrationError_unknownServer(t *testing.T) {
	t.Parallel()
	_, isErr := quickServer(t, map[string]string{"x": `{}`}).nativeCallError("doesnotexist", "x")
	if !isErr {
		t.Error("expected isError=true for unknown server")
	}
}

func TestIntegrationError_unknownTool(t *testing.T) {
	t.Parallel()
	_, isErr := quickServer(t, map[string]string{"x": `{}`}).nativeCallError("svc", "nonexistent")
	if !isErr {
		t.Error("expected isError=true for unknown tool")
	}
}

// TestIntegrationError_upstreamNeverStarts verifies that mini starts successfully even
// when a configured upstream binary does not exist — the server degrades
// gracefully (logs a warning) rather than refusing to start entirely. This
// is important so that one broken server config doesn't block all other
// upstreams from working.
func TestIntegrationError_upstreamNeverStarts(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	configtest.WriteServer(t, cfg, config.ServerConfig{Name: "bad", Command: "/nonexistent_binary_xyz_does_not_exist"})

	stdin, scanner := startMiniCmd(t, cfg)
	c := &mcpClient{stdin: stdin, done: make(chan struct{}), t: t}
	go c.readLoop(scanner)
	// Server must respond to initialize (not crash)
	c.mustCall("initialize", map[string]any{
		"protocolVersion": "2024-11-05",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "test", "version": "0"},
	})
}

func TestIntegrationError_malformedRequest(t *testing.T) {
	t.Parallel()
	client := quickServer(t, map[string]string{"get_item": `{"id":1}`})
	fmt.Fprint(client.stdin, "NOT_VALID_JSON_GARBAGE\n")
	e := client.execResult("svc", "get_item", nil)
	if e.IsError {
		t.Error("server should continue serving after a malformed request")
	}
}

func TestIntegrationCLI_aCommandThatPrintsTextSaysWhatHappened(t *testing.T) {
	t.Parallel()
	notMCP := "connect to svc: its command printed text that isn't MCP and exited (exit status 1)"
	slow := "connect to svc: no reply within handshake_timeout (2s); raise handshake_timeout in {file} to wait longer; " +
		"it also printed text that isn't MCP"
	for _, tc := range []struct {
		name   string
		script string
		args   []string
		want   string
	}{
		{name: "call, printing then exiting", script: "echo hello; exit 1", args: []string{"call", "svc", "x"}, want: notMCP},
		{name: "ls, printing then exiting", script: "echo hello; exit 1", args: []string{"ls", "svc"}, want: notMCP},
		{name: "status, printing then starting slowly", script: "echo starting; exec sleep 30", args: []string{"status"}, want: slow},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg := t.TempDir()
			configtest.WriteServer(t, cfg, config.ServerConfig{
				Name: "svc", Command: "sh", Args: []string{"-c", tc.script}, HandshakeTimeout: "2s",
			})
			stdout, stderr, code := runCLI(t, cfg, tc.args...)
			want := strings.ReplaceAll(tc.want, "{file}", config.ServerPath(cfg, "svc"))
			if code == 0 || !strings.Contains(stdout+stderr, want) {
				t.Fatalf("mini %v exited %d\nstdout: %s\nstderr: %s\nwant %q", tc.args, code, stdout, stderr, want)
			}
		})
	}
}

func writeSlowGetItemServer(t *testing.T, toolTimeout string) string {
	t.Helper()
	cfg := t.TempDir()
	writeFaultServer(t, faultServerParams{
		ConfigDir: cfg, ServerName: "svc", Fixtures: mockFixtureDir(t, map[string]string{"get_item": `{"id":1}`}),
		FaultJSON:   `{"tool":"get_item","method":"tools/call","type":"delay","delay_ms":1500}`,
		ToolTimeout: toolTimeout,
	})
	return cfg
}

func TestIntegrationCLICall_toolTimeoutEndsASlowCall(t *testing.T) {
	t.Parallel()
	cfg := writeSlowGetItemServer(t, "300ms")
	_, stderr, code := runCLI(t, cfg, "call", "svc", "get_item")
	want := "mini: svc's get_item didn't finish within tool_timeout (300ms); raise tool_timeout in " +
		config.ServerPath(cfg, "svc") + " to allow longer; the tool may still finish, so check before you repeat it\n"
	if code != 1 || stderr != want {
		t.Fatalf(
			"mini call on a 1.5s tool with tool_timeout 300ms: exit %d, stderr %q; want exit 1, %q",
			code,
			stderr,
			want,
		)
	}
}

func TestIntegrationCLICall_longerToolTimeoutLetsASlowCallFinish(t *testing.T) {
	t.Parallel()
	cfg := writeSlowGetItemServer(t, "10s")
	stdout, stderr, code := runCLI(t, cfg, "call", "svc", "get_item")
	if code != 0 || !strings.Contains(stdout, `"id": 1`) {
		t.Fatalf("mini call on a 1.5s tool with tool_timeout 10s: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}

func TestIntegrationCLI_commandServerThatNeverAnswersStopsAtHandshakeTimeout(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		args     []string
		wantCode int
	}{{args: []string{"call", "svc", "get_item"}, wantCode: 2}, {args: []string{"ls", "svc"}, wantCode: 1}} {
		t.Run(tc.args[0], func(t *testing.T) {
			t.Parallel()
			cfg := t.TempDir()
			writeFaultServer(t, faultServerParams{
				ConfigDir: cfg, ServerName: "svc", Fixtures: mockFixtureDir(t, map[string]string{"get_item": `{}`}),
				FaultJSON: `{"method":"initialize","type":"hang"}`, HandshakeTimeout: "500ms",
			})
			_, stderr, code := runCLI(t, cfg, tc.args...)
			want := "mini: connect to svc: it didn't start within handshake_timeout (500ms). Run its command in a " +
				"terminal to see why, or raise handshake_timeout in " + config.ServerPath(cfg, "svc") + "\n"
			if code != tc.wantCode || stderr != want {
				t.Fatalf("mini %v: exit %d, stderr %q; want exit %d, %q", tc.args, code, stderr, tc.wantCode, want)
			}
		})
	}
}

func TestIntegrationCLICall_aTimedOutCallStopsTheServerProcess(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	control := filepath.Join(t.TempDir(), "control")
	writeFaultServer(t, faultServerParams{
		ConfigDir: cfg, ServerName: "svc", Fixtures: mockFixtureDir(t, map[string]string{"get_item": `{}`}),
		FaultJSON: `{"tool":"get_item","method":"tools/call","type":"hang"}`, ToolTimeout: "1s", ControlFile: control,
	})
	_, stderr, code := runCLI(t, cfg, "call", "svc", "get_item")
	if code != 1 || !strings.Contains(stderr, "didn't finish within tool_timeout (1s)") {
		t.Fatalf(
			"mini call on a tool that never answers: exit %d, stderr %q; want exit 1 naming tool_timeout",
			code,
			stderr,
		)
	}
	waitUntilFakeExited(t, waitForControlFile(t, control))
}

func TestIntegrationCLICall_aURLServerThatNeverAnswersStopsAtHandshakeTimeout(t *testing.T) {
	t.Parallel()
	silent := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(
			io.Discard,
			r.Body,
		) // read it because, unread, mini hanging up goes unseen and Close waits forever
		<-r.Context().Done()
	}))
	t.Cleanup(silent.Close)
	cfg := t.TempDir()
	configtest.WriteServer(t, cfg, config.ServerConfig{
		Name: "svc", Transport: config.TransportHTTP, URL: silent.URL + "/mcp", HandshakeTimeout: "500ms",
	})
	_, stderr, code := runCLI(t, cfg, "call", "svc", "get_item")
	want := "mini: connect to svc: no reply within handshake_timeout (500ms); raise handshake_timeout in " +
		config.ServerPath(cfg, "svc") + " to wait longer\n"
	if code != 1 || stderr != want {
		t.Fatalf(
			"mini call on a URL server that never answers: exit %d, stderr %q; want exit 1, %q",
			code,
			stderr,
			want,
		)
	}
}
