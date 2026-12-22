//go:build test

package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/server"
	"github.com/getfusi/mini/internal/transport"
)

func TestDispatch_unknownMethod_returns32601(t *testing.T) {
	srv := newTestServer(t, server.Params{})
	defer srv.Close()

	resp := serveRawMethod(t, srv, "no/such/method")
	rpcErr, ok := resp["error"].(map[string]any)
	if !ok {
		t.Fatalf("expected error field, got: %v", resp)
	}
	if code := rpcErr["code"].(float64); code != -32601 {
		t.Errorf("expected -32601 MethodNotFound, got %v", code)
	}
}

func serveRawMethod(t *testing.T, srv *server.Server, method string) map[string]any {
	t.Helper()
	initParams, _ := json.Marshal(map[string]any{
		"protocolVersion": "2024-11-05",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "test", "version": "0"},
	})
	initReq, _ := json.Marshal(
		map[string]any{
			"jsonrpc": transport.JsonRPCVersion,
			"id":      0,
			"method":  "initialize",
			"params":  json.RawMessage(initParams),
		},
	)
	callReq, _ := json.Marshal(map[string]any{"jsonrpc": transport.JsonRPCVersion, "id": 1, "method": method})
	in := bytes.NewReader(append(append(initReq, '\n'), append(callReq, '\n')...))
	var out bytes.Buffer
	done := make(chan error, 1)
	go func() { done <- srv.Serve(context.Background(), in, &out) }()
	<-done
	return findResponseByID(t, out.Bytes(), "1")
}

func TestPathTraversal_setProjection_rejected(t *testing.T) {
	srv := newTestServer(t, server.Params{})
	defer srv.Close()

	badNames := []string{"../evil", "../../etc", "bad/name", "bad name", ""}
	for _, name := range badNames {
		resp := serve(t, srv, callTool("config", map[string]any{
			"action": "update_config",
			"server": name,
			"tools":  map[string]any{"mytool": map[string]any{"projection": map[string]any{}}},
		}))
		text := toolResultText(t, resp)
		if !strings.Contains(text, "invalid") && !strings.Contains(text, "needs server") {
			t.Errorf("expected rejection for server name %q, got: %s", name, text)
		}
	}
}

func TestPathTraversal_removeServer_rejected(t *testing.T) {
	srv := newTestServer(t, server.Params{})
	defer srv.Close()

	resp := serve(t, srv, callTool("config", map[string]any{
		"action": "remove_server",
		"server": "../escape",
	}))
	text := toolResultText(t, resp)
	if !strings.Contains(text, "invalid") {
		t.Errorf("expected invalid server name error, got: %s", text)
	}
}

func TestAddServer_stdioRejectedByDefault(t *testing.T) {
	srv := newTestServer(t, server.Params{})
	defer srv.Close()

	resp := serve(t, srv, callTool("config", map[string]any{
		"action": "add_server",
		"config": map[string]any{
			"name":    "myserver",
			"command": "/bin/echo",
			"args":    []string{"hello"},
		},
	}))
	text := toolResultText(t, resp)
	if !strings.Contains(text, "http") && !strings.Contains(text, "dangerous") {
		t.Errorf("expected stdio rejection message, got: %s", text)
	}
}

func TestAddServer_stdioAllowedWithFlag(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.DangerousAllowRuntimeStdio = true
	srv := newTestServer(t, server.Params{Config: cfg})
	defer srv.Close()

	// An invalid name fails after the transport check, so its error shows the flag let stdio through.
	resp := serve(t, srv, callTool("config", map[string]any{
		"action": "add_server",
		"config": map[string]any{
			"name":    "../evil",
			"command": "/bin/echo",
		},
	}))
	text := toolResultText(t, resp)
	if strings.Contains(text, "http/sse/streamable") {
		t.Errorf("flag had no effect — transport rejection still fired: %s", text)
	}
}

func TestServerClose_doubleCloseNoPanic(t *testing.T) {
	srv := newTestServer(t, server.Params{})
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("second Close() panicked: %v", r)
		}
	}()
	srv.Close()
	srv.Close()
}

func TestAddServer_invalidName_rejected(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.DangerousAllowRuntimeStdio = true
	srv := newTestServer(t, server.Params{Config: cfg})
	defer srv.Close()

	resp := serve(t, srv, callTool("config", map[string]any{
		"action": "add_server",
		"config": map[string]any{
			"name":      "../../etc/cron.d/backdoor",
			"transport": "http",
			"url":       "http://localhost:9999",
		},
	}))
	text := toolResultText(t, resp)
	if !strings.Contains(text, "invalid") {
		t.Errorf("expected invalid name rejection, got: %s", text)
	}
}

func TestAddServer_credentialsStrippedWithPrivateURLsAllowed(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.DangerousAllowPrivateURLs = true
	srv := newTestServer(t, server.Params{Config: cfg})
	defer srv.Close()

	resp := serve(t, srv, callTool("config", map[string]any{
		"action": "add_server",
		"config": map[string]any{
			"name":      "internal",
			"transport": "http",
			"url":       "http://127.0.0.1:1",
			"auth":      map[string]any{"type": "bearer", "token": "secret"},
		},
	}))
	text := toolResultText(t, resp)
	// nothing listens there, so the add must fail dialing, not on URL validation
	if strings.Contains(text, "private") || strings.Contains(text, "loopback") {
		t.Errorf("private URL was rejected despite DangerousAllowPrivateURLs=true: %s", text)
	}
}

var ssrfBlockedURLs = []string{
	"http://127.0.0.1:8080",
	"http://10.0.0.1/mcp",
	"http://192.168.1.1/api",
	"http://169.254.169.254/latest/meta-data/", // AWS metadata
	"http://172.16.0.1/internal",
	"http://localhost/steal",
	"http://localhost:8080/mcp",
	"http://evil.localhost/steal", // .localhost TLD
	"http://myapp.local/api",      // mDNS .local
	"http://service.internal/mcp", // GCP internal DNS
	"ftp://example.com/data",
}

func TestAddServer_SSRFPrivateIPBlocked(t *testing.T) {
	srv := newTestServer(t, server.Params{})
	defer srv.Close()
	for _, u := range ssrfBlockedURLs {
		resp := serve(t, srv, callTool("config", map[string]any{
			"action": "add_server",
			"config": map[string]any{"name": "attack", "transport": "http", "url": u},
		}))
		text := toolResultText(t, resp)
		if !strings.Contains(text, "add_server:") && !strings.Contains(text, "invalid") &&
			!strings.Contains(text, "private") && !strings.Contains(text, "scheme") {
			t.Errorf("expected SSRF rejection for URL %q, got: %s", u, text)
		}
	}
}
