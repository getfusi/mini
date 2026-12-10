//go:build test

package server_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
	"github.com/getfusi/mini/internal/mcptest"
	"github.com/getfusi/mini/internal/testutil"
)

func TestConfigAddServer_nameCaseInsensitive(t *testing.T) {
	t.Run("saves the server in lowercase and answers with that name", func(t *testing.T) {
		e := newConfigToolEnv(t)
		upstream := mcptest.NewHTTP(t, mcptest.Upstream{Tools: pingTools})

		text, failed := e.addServer(map[string]any{"name": "GitHub", "transport": "http", "url": upstream.URL})

		if failed || !strings.Contains(text, `"server":"github"`) {
			t.Fatalf("add_server = %s, failed %v; want it to answer with github", text, failed)
		}
		testutil.ReadFile(t, filepath.Join(e.dir, "servers", "github.yaml"))
		if e.srv.ToolCount("github") == 0 {
			t.Error("github is not connected under its saved name")
		}
	})

	t.Run("refuses a name matching a saved server in any case, naming it", func(t *testing.T) {
		e := newConfigToolEnv(t)
		configtest.WriteServer(t, e.dir, config.ServerConfig{Name: "GitHub", Command: "run"})

		text, failed := e.addServer(map[string]any{"name": "github", "transport": "http", "url": "http://127.0.0.1:1"})

		if !failed || !strings.Contains(text, "a server named GitHub already exists") {
			t.Errorf("add_server = %q, failed %v; want a refusal naming GitHub", text, failed)
		}
	})
}

func TestConfigRemoveServer_nameInAnotherCase_removesEverythingUnderTheSavedName(t *testing.T) {
	t.Run("a server added as GitHub and removed as GitHub", func(t *testing.T) {
		e := newConfigToolEnv(t)
		upstream := mcptest.NewHTTP(t, mcptest.Upstream{Tools: pingTools})
		if text, failed := e.addServer(
			map[string]any{"name": "GitHub", "transport": "http", "url": upstream.URL},
		); failed {
			t.Fatalf("add_server: %s", text)
		}
		e.setServerProjection("GitHub", "ping")

		if text, failed := e.removeServer("GitHub"); failed {
			t.Fatalf("remove_server: %s", text)
		}

		e.assertGone("github")
	})

	t.Run("a server connected as GitHub and removed as github", func(t *testing.T) {
		e := newConfigToolEnv(t)
		configtest.WriteServer(t, e.dir, config.ServerConfig{Name: "GitHub", Command: "run"})
		e.connectFake("GitHub")
		e.setServerProjection("GitHub", "ping")

		if text, failed := e.removeServer("github"); failed {
			t.Fatalf("remove_server: %s", text)
		}

		e.assertGone("GitHub")
	})
}

func TestConfigGetProjection_nameInAnotherCase_readsTheSavedServersRules(t *testing.T) {
	e := newConfigToolEnv(t)
	configtest.WriteServer(t, e.dir, config.ServerConfig{Name: "GitHub", Command: "run"})
	e.connectFake("GitHub")
	e.setServerProjection("github", "ping")

	text, failed := e.call(map[string]any{"action": "get_projection", "server": "GITHUB", "tool": "ping"})

	if failed || !strings.Contains(text, `"tool":"GitHub.ping"`) || !strings.Contains(text, `"server":{`) {
		t.Errorf("get_projection(GITHUB) = %s, want GitHub.ping with the rule set_projection(github) saved", text)
	}
	if e.srv.LiveProjection("GitHub", "ping") == nil {
		t.Error("set_projection(github) did not publish the rule under GitHub")
	}
}

func (e configToolEnv) connectFake(name string) {
	e.t.Helper()
	if err := e.srv.AddConnection(context.Background(), config.ServerConfig{Name: name}, fakeConn("ping")); err != nil {
		e.t.Fatal(err)
	}
}

func (e configToolEnv) setServerProjection(server, tool string) {
	e.t.Helper()
	text, failed := e.call(map[string]any{
		"action": "set_projection", "server": server, "tool": tool,
		"projection": map[string]any{"string_limits": map[string]any{"text": 10}},
	})
	if failed {
		e.t.Fatalf("set_projection(%s): %s", server, text)
	}
}

func (e configToolEnv) assertGone(savedName string) {
	e.t.Helper()
	if tools := toolListJSON(e.t, serve(e.t, e.srv, rpc("tools/list", nil))); strings.Contains(tools, savedName+"__") {
		e.t.Errorf("tools/list = %s, want no %s tools after remove_server", tools, savedName)
	}
	if e.srv.LiveProjection(savedName, "ping") != nil {
		e.t.Errorf("%s's projection is still live after remove_server", savedName)
	}
	if e.isSaved(savedName) {
		e.t.Errorf("servers/%s.yaml is still saved", savedName)
	}
}
