//go:build test

package server

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
	"github.com/getfusi/mini/internal/testutil"
	"github.com/getfusi/mini/internal/transport"
)

func hideTestServer(t *testing.T, sc config.ServerConfig) *Server {
	t.Helper()
	srv := newInternalTestServer(t)
	sc.Name, sc.Command = "svc", "run"
	configtest.WriteServer(t, srv.configDir, sc)
	listed := transport.ToolList{Tools: []transport.ToolDefinition{
		{Name: "a", InputSchema: json.RawMessage(`{}`)}, {Name: "b", InputSchema: json.RawMessage(`{}`)},
	}}
	srv.startWith(sc, func(context.Context) (transport.Connection, transport.ToolList, error) {
		return &transport.FakeConnection{}, listed, nil
	})
	srv.WaitForOpenLoops()
	return srv
}

func configureHide(t *testing.T, srv *Server, p configureParams) (map[string]any, error) {
	t.Helper()
	p.Action = "hide_tools"
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	reply, err := srv.handleConfigure(context.Background(), raw, newSession(clock.System()))
	got, _ := reply.(map[string]any)
	return got, err
}

func savedServer(t *testing.T, srv *Server) config.ServerConfig {
	t.Helper()
	sc, found, err := config.LookupServer(srv.configDir, "svc")
	if err != nil || !found {
		t.Fatalf("LookupServer svc = found %v, %v", found, err)
	}
	return sc
}

func TestConfigureHideTools(t *testing.T) {
	t.Run("hides tools now and keeps the names already hidden", func(t *testing.T) {
		srv := hideTestServer(t, config.ServerConfig{Permissions: &config.PermissionsConfig{Hidden: []string{"b"}}})

		reply, err := configureHide(t, srv, configureParams{ServerName: "svc", Tools: []string{"a"}})

		hidden, ok := reply["hidden"].([]string)
		if err != nil || !ok || reply["new_tools"] != "visible" || !slices.Equal(hidden, []string{"b", "a"}) {
			t.Errorf("reply = %v, %v; want new_tools visible and hidden [b a]", reply, err)
		}
		if got := registeredToolNames(srv); len(got) != 0 {
			t.Errorf("tools after hiding a = %v, want none", got)
		}
	})

	t.Run("under new_tools hidden, hiding removes the tool from visible", func(t *testing.T) {
		srv := hideTestServer(t, config.ServerConfig{
			Permissions: &config.PermissionsConfig{NewTools: config.NewToolsHidden, Visible: []string{"a", "b"}},
		})

		reply, err := configureHide(t, srv, configureParams{ServerName: "svc", Tools: []string{"a"}})

		visible, ok := reply["visible"].([]string)
		if err != nil || !ok || reply["new_tools"] != "hidden" || !slices.Equal(visible, []string{"b"}) {
			t.Fatalf("reply = %v, %v; want visible [b]", reply, err)
		}
		if got := registeredToolNames(srv); !slices.Equal(got, []string{"svc.b"}) {
			t.Errorf("tools after hiding a = %v, want only svc.b", got)
		}
		if perms := savedServer(t, srv).Permissions; !slices.Equal(perms.Visible, []string{"b"}) {
			t.Errorf("saved permissions = %+v, want visible [b]", perms)
		}
	})

	t.Run("hides a tool named by its alias behind the server prefix, saving the server's own name", func(t *testing.T) {
		srv := hideTestServer(t, config.ServerConfig{
			Projections: map[string]*config.ProjectionConfig{"a": {Alias: "renamed"}},
		})
		if got := registeredToolNames(srv); !slices.Equal(got, []string{"svc.b", "svc.renamed"}) {
			t.Fatalf("tools before = %v, want svc.b and svc.renamed", got)
		}

		if _, err := configureHide(
			t,
			srv,
			configureParams{ServerName: "svc", Tools: []string{"svc__renamed"}},
		); err != nil {
			t.Fatal(err)
		}

		if got := registeredToolNames(srv); !slices.Equal(got, []string{"svc.b"}) {
			t.Errorf("tools after hiding svc__renamed = %v, want only svc.b", got)
		}
		if perms := savedServer(t, srv).Permissions; !slices.Equal(perms.Listed(), []string{"a"}) {
			t.Errorf("saved permissions = %+v, want the server's own name a", perms)
		}
	})

	t.Run("hides the real tool when named as the client shows it, whatever the case", func(t *testing.T) {
		for _, seen := range []string{"mcp__mini__svc__a", "SVC__a"} {
			srv := hideTestServer(t, config.ServerConfig{})

			if _, err := configureHide(t, srv, configureParams{ServerName: "svc", Tools: []string{seen}}); err != nil {
				t.Fatalf("hide %q: %v", seen, err)
			}

			if got := registeredToolNames(srv); !slices.Equal(got, []string{"svc.b"}) {
				t.Errorf("tools after hiding %q = %v, want only svc.b", seen, got)
			}
			if perms := savedServer(t, srv).Permissions; !slices.Equal(perms.Listed(), []string{"a"}) {
				t.Errorf("saved permissions after hiding %q = %+v, want a", seen, perms)
			}
		}
	})

	t.Run("keeps a hand edit made to the file after the server loaded it", func(t *testing.T) {
		srv := hideTestServer(t, config.ServerConfig{})
		configtest.WriteServer(t, srv.configDir, config.ServerConfig{
			Name: "svc", Command: "run", Permissions: &config.PermissionsConfig{Hidden: []string{"b"}},
		})

		if _, err := configureHide(t, srv, configureParams{ServerName: "svc", Tools: []string{"a"}}); err != nil {
			t.Fatal(err)
		}

		if perms := savedServer(t, srv).Permissions; !slices.Equal(perms.Listed(), []string{"b", "a"}) {
			t.Errorf("saved permissions = %+v, want the hand-edited b and the new a", perms)
		}
	})

	t.Run("refuses a server that isn't connected and leaves its file alone", func(t *testing.T) {
		srv := newInternalTestServer(t)
		configtest.WriteServer(t, srv.configDir, config.ServerConfig{Name: "svc", Command: "run"})
		path := config.ServerPath(srv.configDir, "svc")
		before := testutil.ReadFile(t, path)

		_, err := configureHide(t, srv, configureParams{ServerName: "svc", Tools: []string{"a"}})

		if err == nil || !strings.Contains(err.Error(), "svc isn't connected") {
			t.Errorf("error = %v, want it to say svc isn't connected", err)
		}
		if after := testutil.ReadFile(t, path); string(after) != string(before) {
			t.Errorf("server file changed:\n%s", after)
		}
	})

	t.Run("refuses a bad request, says what to fix, and saves nothing", func(t *testing.T) {
		cases := map[string]struct {
			server string
			tools  []string
			want   string
		}{
			"a tool the server doesn't have": {
				"svc",
				[]string{"a", "nope"},
				"svc has no tool nope; `mini ls svc` lists its tools",
			},
			"invalid tool name":   {"svc", []string{"a b"}, "invalid tool name"},
			"unknown server":      {"nope", []string{"a"}, "nope isn't connected"},
			"no tools":            {"svc", nil, "needs tools"},
			"invalid server name": {"a__b", []string{"a"}, "invalid server name"},
		}
		for name, tc := range cases {
			t.Run(name, func(t *testing.T) {
				srv := hideTestServer(t, config.ServerConfig{})
				path := config.ServerPath(srv.configDir, "svc")
				before := testutil.ReadFile(t, path)

				_, err := configureHide(t, srv, configureParams{ServerName: tc.server, Tools: tc.tools})

				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Errorf("error = %v, want it to say %q", err, tc.want)
				}
				if after := testutil.ReadFile(t, path); string(after) != string(before) {
					t.Errorf("server file changed after a refused request:\n%s", after)
				}
			})
		}
	})
}
