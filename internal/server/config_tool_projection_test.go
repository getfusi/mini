//go:build test

package server_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/transport"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
	"github.com/getfusi/mini/internal/server"
)

type projectionReport struct {
	Tool  string                              `json:"tool"`
	Rules map[string]*config.ProjectionConfig `json:"rules"`
}

func configCall(id int, args map[string]any) map[string]any {
	return map[string]any{
		"jsonrpc": transport.JsonRPCVersion,
		"id":      id,
		"method":  "tools/call",
		"params":  map[string]any{"name": "config", "arguments": args},
	}
}

type getProjectionParams struct {
	T         *testing.T
	Server    *server.Server
	SessionID string
	Tool      string
}

func getProjection(params getProjectionParams) projectionReport {
	params.T.Helper()
	resp := postMCP(
		postMCPParams{
			T:         params.T,
			Server:    params.Server,
			SessionID: params.SessionID,
			Msg:       configCall(10, map[string]any{"action": "get_projection", "server": "svc", "tool": params.Tool}),
		},
	)
	var report projectionReport
	if err := json.Unmarshal([]byte(toolResultText(params.T, resp)), &report); err != nil {
		params.T.Fatalf("get_projection %s: %v", params.Tool, err)
	}
	return report
}

func newProjectionServer(
	t *testing.T,
	sessionID string,
	projections map[string]*config.ProjectionConfig,
) *server.Server {
	t.Helper()
	srv := newTestServer(t, server.Params{})
	addEdgeConn(
		addConnectionParams{
			T:          t,
			Server:     srv,
			Config:     config.ServerConfig{Name: "svc", Projections: projections},
			Connection: fakeConn("getData", "other"),
		},
	)
	postMCP(postMCPParams{T: t, Server: srv, SessionID: sessionID, Msg: initMsg()})
	return srv
}

func assertReport(t *testing.T, got, want projectionReport) {
	t.Helper()
	if len(want.Rules) == 0 && len(got.Rules) == 0 {
		got.Rules, want.Rules = nil, nil
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("get_projection = %+v, want %+v", got, want)
	}
}

func TestConfigureGetProjection_reportsTheServerRuleAndThisSessionsOverride(t *testing.T) {
	const sessionID = "cccccccc-cccc-cccc-cccc-000000000010"
	own := &config.ProjectionConfig{Exclude: []string{"secret"}}
	srv := newProjectionServer(t, sessionID, map[string]*config.ProjectionConfig{"getData": own})

	assertReport(
		t,
		getProjection(getProjectionParams{T: t, Server: srv, SessionID: sessionID, Tool: "getData"}),
		projectionReport{Tool: "svc.getData", Rules: map[string]*config.ProjectionConfig{"server": own}},
	)

	postMCP(postMCPParams{T: t, Server: srv, SessionID: sessionID, Msg: setGetDataProjection(11, true)})

	session := &config.ProjectionConfig{IncludeOnly: []string{"b"}}
	assertReport(
		t,
		getProjection(getProjectionParams{T: t, Server: srv, SessionID: sessionID, Tool: "getData"}),
		projectionReport{
			Tool:  "svc.getData",
			Rules: map[string]*config.ProjectionConfig{"session": session, "server": own},
		},
	)
}

func TestConfigureGetProjection_aToolWithoutRulesReportsNoRules(t *testing.T) {
	const sessionID = "cccccccc-cccc-cccc-cccc-000000000011"
	srv := newProjectionServer(t, sessionID, nil)

	assertReport(
		t,
		getProjection(getProjectionParams{T: t, Server: srv, SessionID: sessionID, Tool: "getData"}),
		projectionReport{Tool: "svc.getData"},
	)
}

func TestConfigureGetProjection_acceptsTheAliasOrTheUpstreamName(t *testing.T) {
	const sessionID = "cccccccc-cccc-cccc-cccc-000000000012"
	rule := &config.ProjectionConfig{Alias: "fetch", Exclude: []string{"secret"}}
	srv := newProjectionServer(t, sessionID, map[string]*config.ProjectionConfig{"getData": rule})

	assertReport(
		t,
		getProjection(getProjectionParams{T: t, Server: srv, SessionID: sessionID, Tool: "fetch"}),
		projectionReport{Tool: "svc.fetch", Rules: map[string]*config.ProjectionConfig{"server": rule}},
	)
	assertReport(
		t,
		getProjection(getProjectionParams{T: t, Server: srv, SessionID: sessionID, Tool: "getData"}),
		projectionReport{Tool: "svc.getData", Rules: map[string]*config.ProjectionConfig{"server": rule}},
	)
}

func TestConfigureGetProjection_aRuleReadBackCanBeChangedWithoutLosingTheRest(t *testing.T) {
	const sessionID = "cccccccc-cccc-cccc-cccc-000000000013"
	srv := newProjectionServer(
		t,
		sessionID,
		map[string]*config.ProjectionConfig{
			"getData": {Exclude: []string{"secret"}, StringLimits: map[string]int{"body": 100}},
		},
	)

	rule := getProjection(getProjectionParams{T: t, Server: srv, SessionID: sessionID, Tool: "getData"}).Rules["server"]
	rule.StringLimits["body"] = 500
	saved := postMCP(
		postMCPParams{
			T:         t,
			Server:    srv,
			SessionID: sessionID,
			Msg: configCall(
				11,
				map[string]any{"action": "set_projection", "server": "svc", "tool": "getData", "projection": rule},
			),
		},
	)
	if result, _ := saved["result"].(map[string]any); result == nil || result["isError"] == true {
		t.Fatalf("set_projection = %v", saved)
	}

	want := &config.ProjectionConfig{Exclude: []string{"secret"}, StringLimits: map[string]int{"body": 500}}
	assertReport(
		t,
		getProjection(getProjectionParams{T: t, Server: srv, SessionID: sessionID, Tool: "getData"}),
		projectionReport{Tool: "svc.getData", Rules: map[string]*config.ProjectionConfig{"server": want}},
	)
}

func TestConfigureProjection_anAliasTheServerRejectedNamesTheRealTool(t *testing.T) {
	const sessionID = "cccccccc-cccc-cccc-cccc-000000000017"
	aliased, other := &config.ProjectionConfig{
		Alias:   "other",
		Exclude: []string{"secret"},
	}, &config.ProjectionConfig{
		Exclude: []string{"b"},
	}
	srv := newProjectionServer(t, sessionID, map[string]*config.ProjectionConfig{"getData": aliased, "other": other})

	assertReport(
		t,
		getProjection(getProjectionParams{T: t, Server: srv, SessionID: sessionID, Tool: "other"}),
		projectionReport{Tool: "svc.other", Rules: map[string]*config.ProjectionConfig{"server": other}},
	)

	postMCP(
		postMCPParams{
			T:         t,
			Server:    srv,
			SessionID: sessionID,
			Msg: configCall(
				11,
				map[string]any{
					"action":     "set_projection",
					"server":     "svc",
					"tool":       "other",
					"projection": map[string]any{"exclude": []string{"c"}},
				},
			),
		},
	)

	assertReport(
		t,
		getProjection(getProjectionParams{T: t, Server: srv, SessionID: sessionID, Tool: "getData"}),
		projectionReport{Tool: "svc.getData", Rules: map[string]*config.ProjectionConfig{"server": aliased}},
	)
	assertReport(
		t,
		getProjection(getProjectionParams{T: t, Server: srv, SessionID: sessionID, Tool: "other"}),
		projectionReport{
			Tool:  "svc.other",
			Rules: map[string]*config.ProjectionConfig{"server": {Exclude: []string{"c"}}},
		},
	)
}

func TestConfigureProjection_anAliasTwoToolsClaimNamesNoTool(t *testing.T) {
	const sessionID = "cccccccc-cccc-cccc-cccc-000000000018"
	first, second := &config.ProjectionConfig{
		Alias:   "dup",
		Exclude: []string{"a"},
	}, &config.ProjectionConfig{
		Alias:   "dup",
		Exclude: []string{"b"},
	}
	srv := newProjectionServer(t, sessionID, map[string]*config.ProjectionConfig{"getData": first, "other": second})

	assertIsErrorResult(
		t,
		postMCP(
			postMCPParams{
				T:         t,
				Server:    srv,
				SessionID: sessionID,
				Msg:       configCall(11, map[string]any{"action": "get_projection", "server": "svc", "tool": "dup"}),
			},
		),
	)
	postMCP(
		postMCPParams{
			T:         t,
			Server:    srv,
			SessionID: sessionID,
			Msg: configCall(
				12,
				map[string]any{
					"action":     "set_projection",
					"server":     "svc",
					"tool":       "dup",
					"projection": map[string]any{"exclude": []string{"c"}},
				},
			),
		},
	)

	assertReport(
		t,
		getProjection(getProjectionParams{T: t, Server: srv, SessionID: sessionID, Tool: "getData"}),
		projectionReport{Tool: "svc.getData", Rules: map[string]*config.ProjectionConfig{"server": first}},
	)
	assertReport(
		t,
		getProjection(getProjectionParams{T: t, Server: srv, SessionID: sessionID, Tool: "other"}),
		projectionReport{Tool: "svc.other", Rules: map[string]*config.ProjectionConfig{"server": second}},
	)
}

func newServerAwaitingAuthorization(
	t *testing.T,
	sessionID string,
	projections map[string]*config.ProjectionConfig,
) *server.Server {
	t.Helper()
	upstream := httptest.NewServer(http.HandlerFunc(requireBearer))
	t.Cleanup(upstream.Close)
	sc := config.ServerConfig{Name: "svc", Transport: "http", URL: upstream.URL, Projections: projections}
	dir := t.TempDir()
	configtest.WriteServer(t, dir, sc)
	srv := newTestServer(t, server.Params{ConfigDir: dir})
	srv.ConnectUpstreams([]config.ServerConfig{sc})
	srv.WaitForOpenLoops()
	postMCP(postMCPParams{T: t, Server: srv, SessionID: sessionID, Msg: initMsg()})
	return srv
}

func TestConfigureGetProjection_readsAServerStillAwaitingAuthorization(t *testing.T) {
	const sessionID = "cccccccc-cccc-cccc-cccc-000000000015"
	rule := &config.ProjectionConfig{Alias: "fetch", Exclude: []string{"secret"}}
	srv := newServerAwaitingAuthorization(t, sessionID, map[string]*config.ProjectionConfig{"getData": rule})

	assertReport(
		t,
		getProjection(getProjectionParams{T: t, Server: srv, SessionID: sessionID, Tool: "getData"}),
		projectionReport{Tool: "svc.getData", Rules: map[string]*config.ProjectionConfig{"server": rule}},
	)
	assertReport(
		t,
		getProjection(getProjectionParams{T: t, Server: srv, SessionID: sessionID, Tool: "fetch"}),
		projectionReport{Tool: "svc.fetch", Rules: map[string]*config.ProjectionConfig{"server": rule}},
	)
	assertReport(
		t,
		getProjection(getProjectionParams{T: t, Server: srv, SessionID: sessionID, Tool: "other"}),
		projectionReport{Tool: "svc.other"},
	)
}

func TestConfigureProjection_beforeConnectingDropsTheAliasesTheServerWouldReject(t *testing.T) {
	t.Run("an alias that is another tool's name", func(t *testing.T) {
		const sessionID = "cccccccc-cccc-cccc-cccc-000000000019"
		aliased, other := &config.ProjectionConfig{
			Alias:   "other",
			Exclude: []string{"secret"},
		}, &config.ProjectionConfig{
			Exclude: []string{"b"},
		}
		srv := newServerAwaitingAuthorization(
			t,
			sessionID,
			map[string]*config.ProjectionConfig{"getData": aliased, "other": other},
		)

		assertReport(
			t,
			getProjection(getProjectionParams{T: t, Server: srv, SessionID: sessionID, Tool: "other"}),
			projectionReport{Tool: "svc.other", Rules: map[string]*config.ProjectionConfig{"server": other}},
		)
		postMCP(
			postMCPParams{
				T:         t,
				Server:    srv,
				SessionID: sessionID,
				Msg: configCall(
					11,
					map[string]any{
						"action":     "set_projection",
						"server":     "svc",
						"tool":       "other",
						"projection": map[string]any{"exclude": []string{"c"}},
					},
				),
			},
		)
		assertReport(
			t,
			getProjection(getProjectionParams{T: t, Server: srv, SessionID: sessionID, Tool: "getData"}),
			projectionReport{Tool: "svc.getData", Rules: map[string]*config.ProjectionConfig{"server": aliased}},
		)
		assertReport(
			t,
			getProjection(getProjectionParams{T: t, Server: srv, SessionID: sessionID, Tool: "other"}),
			projectionReport{
				Tool:  "svc.other",
				Rules: map[string]*config.ProjectionConfig{"server": {Exclude: []string{"c"}}},
			},
		)
	})
	t.Run("an alias two tools claim", func(t *testing.T) {
		const sessionID = "cccccccc-cccc-cccc-cccc-000000000020"
		first, second := &config.ProjectionConfig{
			Alias:   "dup",
			Exclude: []string{"a"},
		}, &config.ProjectionConfig{
			Alias:   "dup",
			Exclude: []string{"b"},
		}
		srv := newServerAwaitingAuthorization(
			t,
			sessionID,
			map[string]*config.ProjectionConfig{"getData": first, "other": second},
		)

		assertReport(
			t,
			getProjection(getProjectionParams{T: t, Server: srv, SessionID: sessionID, Tool: "dup"}),
			projectionReport{Tool: "svc.dup"},
		)
	})
}

func TestConfigureGetProjection_readsAHiddenTool(t *testing.T) {
	const sessionID = "cccccccc-cccc-cccc-cccc-000000000016"
	srv := newTestServer(t, server.Params{})
	hidden := &config.PermissionsConfig{Hidden: []string{"other", "getData"}}
	rule := &config.ProjectionConfig{Alias: "fetch", Exclude: []string{"secret"}}
	addEdgeConn(
		addConnectionParams{
			T:      t,
			Server: srv,
			Config: config.ServerConfig{
				Name:        "svc",
				Permissions: hidden,
				Projections: map[string]*config.ProjectionConfig{"getData": rule},
			},
			Connection: fakeConn("getData", "other"),
		},
	)
	postMCP(postMCPParams{T: t, Server: srv, SessionID: sessionID, Msg: initMsg()})

	assertReport(
		t,
		getProjection(getProjectionParams{T: t, Server: srv, SessionID: sessionID, Tool: "other"}),
		projectionReport{Tool: "svc.other"},
	)
	assertReport(
		t,
		getProjection(getProjectionParams{T: t, Server: srv, SessionID: sessionID, Tool: "fetch"}),
		projectionReport{Tool: "svc.fetch", Rules: map[string]*config.ProjectionConfig{"server": rule}},
	)
}

func TestConfigureGetProjection_rejectsAMissingToolOrAnUnknownServerOrTool(t *testing.T) {
	const sessionID = "cccccccc-cccc-cccc-cccc-000000000014"
	srv := newProjectionServer(t, sessionID, nil)
	cases := map[string]map[string]any{
		"missing tool":                 {"action": "get_projection", "server": "svc"},
		"unknown server":               {"action": "get_projection", "server": "nope", "tool": "getData"},
		"tool the server doesn't list": {"action": "get_projection", "server": "svc", "tool": "getDta"},
	}
	for name, args := range cases {
		t.Run(name, func(t *testing.T) {
			assertIsErrorResult(
				t,
				postMCP(postMCPParams{T: t, Server: srv, SessionID: sessionID, Msg: configCall(12, args)}),
			)
		})
	}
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

func newEnvWithOverlappingToolNames(t *testing.T) configToolEnv {
	t.Helper()
	e := newConfigToolEnv(t)
	configtest.WriteServer(t, e.dir, config.ServerConfig{Name: "svc", Command: "run"})
	if err := e.srv.AddConnection(
		context.Background(),
		config.ServerConfig{Name: "svc"},
		fakeConn("a", "svc__a"),
	); err != nil {
		t.Fatal(err)
	}
	return e
}

func TestConfigureProjection_aNameThatOverlapsTheServerPrefixTargetsTheToolWithThatName(t *testing.T) {
	cases := map[string]string{
		"svc__svc__a":            "svc__a",
		"svc__a":                 "a",
		"mcp__mini__svc__a":      "a",
		"mcp__mini__svc__svc__a": "svc__a",
		"a":                      "a",
	}
	for requested, want := range cases {
		other := map[string]string{"a": "svc__a", "svc__a": "a"}[want]
		t.Run(requested, func(t *testing.T) {
			e := newEnvWithOverlappingToolNames(t)
			e.setServerProjection("svc", requested)
			if e.srv.LiveProjection("svc", want) == nil || e.srv.LiveProjection("svc", other) != nil {
				t.Errorf("set_projection(%s) did not save the rule under %s alone", requested, want)
			}
		})
	}
}

func TestConfigureProjection_aNameNoToolMatchesStillFails(t *testing.T) {
	e := newEnvWithOverlappingToolNames(t)

	text, failed := e.call(map[string]any{"action": "get_projection", "server": "svc", "tool": "svc__nope"})

	if !failed || !strings.Contains(text, `server "svc" has no tool "svc__nope"`) {
		t.Errorf("get_projection(svc__nope) = %s, failed %v; want the no-such-tool error", text, failed)
	}
}
