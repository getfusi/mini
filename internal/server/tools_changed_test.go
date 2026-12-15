//go:build test

package server_test

import (
	"context"
	"testing"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/mcptest"
	"github.com/getfusi/mini/internal/server"
	"github.com/getfusi/mini/internal/transport"
)

func TestNotification_toolsChangedAfterAddServer(t *testing.T) {
	mcp := mcptest.NewHTTP(t, mcptest.Upstream{Tools: pingTools})

	cfg := config.DefaultConfig()
	cfg.DangerousAllowPrivateURLs = true
	srv := newTestServer(t, server.Params{Config: cfg})

	msgs := serveAll(t, srv,
		notification("notifications/initialized", nil),
		callTool("config", map[string]any{
			"action": "add_server",
			"config": map[string]any{"name": "dynamic", "transport": "http", "url": mcp.URL},
		}),
	)

	if n := countMethod(msgs, "notifications/tools/list_changed"); n != 1 {
		t.Fatalf("add_server sent %d notifications/tools/list_changed, want 1; got: %v", n, msgs)
	}
	notification := findMethod(msgs, "notifications/tools/list_changed")
	if params, ok := notification["params"].(map[string]any); ok && params["_meta"] != nil {
		t.Errorf("legacy tools changed notification must be untagged, got: %v", notification)
	}
}

func TestNotification_toolsChangedAfterRemoveServer(t *testing.T) {
	srv := newTestServer(t, server.Params{})
	srv.AddConnection(context.Background(), config.ServerConfig{Name: "svc"}, fakeConn("aTool")) //nolint:errcheck

	msgs := serveAll(t, srv,
		notification("notifications/initialized", nil),
		callTool("config", map[string]any{"action": "remove_server", "server": "svc"}),
	)

	if n := countMethod(msgs, "notifications/tools/list_changed"); n != 1 {
		t.Errorf("remove_server sent %d notifications/tools/list_changed, want 1; got: %v", n, msgs)
	}
}

func TestNotification_toolsChangedAfterSetProjectionChangesAnAlias(t *testing.T) {
	srv := serverWithPing(t, config.ServerConfig{Name: "svc", Command: "run"})

	msgs := serveAll(t, srv,
		notification("notifications/initialized", nil),
		callTool("config", map[string]any{
			"action": "set_projection", "server": "svc", "tool": "ping", "projection": map[string]any{"alias": "check"},
		}),
	)

	if n := countMethod(msgs, "notifications/tools/list_changed"); n != 1 {
		t.Errorf("set_projection of an alias sent %d notifications/tools/list_changed, want 1; got: %v", n, msgs)
	}
	assertCallSuccess(
		assertCallSuccessParams{T: t, Server: srv, ServerName: "svc", ToolName: "check", WantSuccess: true},
	)
}

func TestNotification_toolsChangedAfterReloadChangesAnAlias(t *testing.T) {
	srv := serverWithPing(t, config.ServerConfig{Name: "svc", Command: "run"})
	writeTestServerConfig(t, srv, config.ServerConfig{
		Name: "svc", Command: "run", Projections: map[string]*config.ProjectionConfig{"ping": {Alias: "check"}},
	})

	msgs := serveAll(t, srv,
		notification("notifications/initialized", nil),
		callTool("config", map[string]any{"action": "reload"}),
	)

	if n := countMethod(msgs, "notifications/tools/list_changed"); n != 1 {
		t.Errorf("a reload that changed an alias sent %d notifications/tools/list_changed, want 1; got: %v", n, msgs)
	}
	assertCallSuccess(
		assertCallSuccessParams{T: t, Server: srv, ServerName: "svc", ToolName: "check", WantSuccess: true},
	)
}

func TestNotification_noNotificationWhenSetProjectionOnlyChangesTrimming(t *testing.T) {
	srv := serverWithPing(t, config.ServerConfig{Name: "svc", Command: "run"})

	msgs := serveAll(t, srv,
		notification("notifications/initialized", nil),
		callTool("config", map[string]any{
			"action":     "set_projection",
			"server":     "svc",
			"tool":       "ping",
			"projection": map[string]any{"exclude": []string{"x"}},
		}),
	)

	if n := countMethod(msgs, "notifications/tools/list_changed"); n != 0 {
		t.Errorf("a set_projection that only trims output sent %d notifications/tools/list_changed, want 0", n)
	}
}

func serverWithPing(t *testing.T, sc config.ServerConfig) *server.Server {
	t.Helper()
	srv := newTestServer(t, server.Params{})
	writeTestServerConfig(t, srv, sc)
	if err := srv.AddConnection(context.Background(), sc, fakeConnWithResp("ping")); err != nil {
		t.Fatal(err)
	}
	return srv
}

func TestNotification_noNotificationForOtherConfigureActions(t *testing.T) {
	msgs := serveAll(t, newTestServer(t, server.Params{}),
		callTool("config", map[string]any{"action": "status"}),
	)

	for _, m := range msgs {
		if m["method"] == "notifications/tools/list_changed" {
			t.Errorf("unexpected tools/list_changed for configure status: %v", m)
		}
	}
}

func findMethod(messages []map[string]any, method string) map[string]any {
	for _, message := range messages {
		if message["method"] == method {
			return message
		}
	}
	return nil
}

// "Servers that declared listChanged SHOULD send a notification when tool set changes."
// https://github.com/modelcontextprotocol/modelcontextprotocol/blob/459f1355af9ab1eec00bfa8124d10d4f1d0ab09c/docs/specification/2025-03-26/server/tools.mdx#L139
func TestToolsListChanged_notificationShape(t *testing.T) {
	srv := newTestServer(t, server.Params{})
	srv.AddConnection(context.Background(), config.ServerConfig{Name: "pre"}, fakeConn("existing"))
	msgs := serveAll(t, srv,
		notification(transport.NotificationInitialized, nil),
		callTool("config", map[string]any{"action": "remove_server", "server": "pre"}),
	)
	var found map[string]any
	for _, m := range msgs {
		if m["method"] == transport.NotificationToolsChanged {
			found = m
			break
		}
	}
	if found == nil {
		t.Fatal("tools/list_changed notification not sent after remove_server")
	}
	t.Run("jsonrpc 2.0", func(t *testing.T) {
		if v, _ := found["jsonrpc"].(string); v != transport.JsonRPCVersion {
			t.Errorf("notification jsonrpc = %q, want \"2.0\"", v)
		}
	})
	t.Run("no id", func(t *testing.T) {
		// Notifications MUST NOT have an id field per JSON-RPC spec.
		// https://www.jsonrpc.org/specification#notification
		if _, hasID := found["id"]; hasID {
			t.Errorf("notification must not have id, got: %v", found["id"])
		}
	})
	t.Run("method name", func(t *testing.T) {
		if m, _ := found["method"].(string); m != "notifications/tools/list_changed" {
			t.Errorf("method = %q, want notifications/tools/list_changed", m)
		}
	})
}

func countMethod(messages []map[string]any, method string) int {
	n := 0
	for _, m := range messages {
		if m["method"] == method {
			n++
		}
	}
	return n
}
