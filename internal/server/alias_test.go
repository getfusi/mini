//go:build test

package server_test

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
	"github.com/getfusi/mini/internal/server"
	"github.com/getfusi/mini/internal/transport"
)

func lastCalledTool(t *testing.T, fake *transport.FakeConnection) string {
	t.Helper()
	var p struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(fake.LastParams, &p); err != nil {
		t.Fatalf("unmarshal LastParams: %v", err)
	}
	return p.Name
}

func listNames(t *testing.T, srv *server.Server) map[string]bool {
	t.Helper()
	results := mustListTools(t, srv)
	names := map[string]bool{}
	for _, e := range results {
		names[e["name"].(string)] = true
	}
	return names
}

func TestAlias_listShowsAliasName(t *testing.T) {
	srv := newTestServer(t, server.Params{})

	fake := fakeConn("list_pull_requests", "get_issue")
	proj := map[string]*config.ProjectionConfig{
		"list_pull_requests": {Alias: "list_prs"},
	}
	addTestConnection(
		addConnectionParams{
			T:          t,
			Server:     srv,
			Config:     config.ServerConfig{Name: "gh", Projections: proj},
			Connection: fake,
		},
	)

	names := listNames(t, srv)
	if names["gh__list_pull_requests"] {
		t.Error("real name should not appear in list when aliased")
	}
	if !names["gh__list_prs"] {
		t.Error("alias should appear in list")
	}
	if !names["gh__get_issue"] {
		t.Error("non-aliased tool should still appear under real name")
	}
}

func TestAlias_callRoutesToRealTool(t *testing.T) {
	srv := newTestServer(t, server.Params{})

	fake := fakeConn("list_pull_requests")
	fake.Responses["tools/call"] = json.RawMessage(`{"content":[{"type":"text","text":"[]"}]}`)
	proj := map[string]*config.ProjectionConfig{
		"list_pull_requests": {Alias: "list_prs"},
	}
	addTestConnection(
		addConnectionParams{
			T:          t,
			Server:     srv,
			Config:     config.ServerConfig{Name: "gh", Projections: proj},
			Connection: fake,
		},
	)

	resp := serve(t, srv, callTool("gh__list_prs", map[string]any{}))

	if text := toolResultText(t, resp); text == "" {
		t.Fatal("expected non-empty response")
	}
	if got := lastCalledTool(t, fake); got != "list_pull_requests" {
		t.Errorf("upstream should have received real tool name, got %q", got)
	}
}

func TestAlias_callByRealNameFails(t *testing.T) {
	srv := newTestServer(t, server.Params{})

	fake := fakeConn("list_pull_requests")
	proj := map[string]*config.ProjectionConfig{
		"list_pull_requests": {Alias: "list_prs"},
	}
	addTestConnection(
		addConnectionParams{
			T:          t,
			Server:     srv,
			Config:     config.ServerConfig{Name: "gh", Projections: proj},
			Connection: fake,
		},
	)

	resp := serve(t, srv, callTool("gh__list_pull_requests", map[string]any{}))

	requireRPCError(
		requireRPCErrorParams{T: t, Resp: resp, WantCode: transport.CodeInvalidParams, WantSubstr: "not found"},
	)
}

func TestAlias_invalidAliasUsesRealName(t *testing.T) {
	srv := newTestServer(t, server.Params{})

	fake := fakeConn("my_tool")
	proj := map[string]*config.ProjectionConfig{
		"my_tool": {Alias: "bad alias!"},
	}
	addTestConnection(
		addConnectionParams{
			T:          t,
			Server:     srv,
			Config:     config.ServerConfig{Name: "svc", Projections: proj},
			Connection: fake,
		},
	)

	names := listNames(t, srv)
	if !names["svc__my_tool"] {
		t.Error("tool should appear under real name when alias is invalid")
	}
}

func TestAlias_noProjectionAlias(t *testing.T) {
	srv := newTestServer(t, server.Params{})

	fake := fakeConn("get_issue")
	addTestConnection(addConnectionParams{T: t, Server: srv, Config: config.ServerConfig{Name: "gh"}, Connection: fake})

	names := listNames(t, srv)
	if !names["gh__get_issue"] {
		t.Errorf("non-aliased tool should appear under real name, got: %v", names)
	}
}

func TestAlias_aSessionTrialByAliasTrimsTheToolAndRepliesWithTheAlias(t *testing.T) {
	tr := newTracker(t, "command: fake\nprojections: {list_issues: {alias: issues}}\n")

	reply := tr.mustConfig(`{"action":"update_config","server":"tracker","session_only":true,
		"tools":{"issues":{"projection":{"exclude":["url"]}}}}`)

	tr.assertJSON("reply", reply,
		`{"ok":true,"server":"tracker","session_projections":{"issues":{"exclude":["url"]}}}`)
	text, _ := tr.call("tracker__issues", `{}`)
	if data := parseProxyEnvelope(t, text).Data; data["id"] == nil || data["url"] != nil {
		t.Errorf("issues returned %v, want it without url", data)
	}
}

func TestAlias_serverSetProjectionTakesEffect(t *testing.T) {
	dir := t.TempDir()
	srv := newTestServer(t, server.Params{ConfigDir: dir})
	t.Cleanup(srv.Close)

	payload := `{"id":1,"secret":"hidden","name":"foo"}`
	payloadJSON, _ := json.Marshal(payload)
	fake := &transport.FakeConnection{
		Tools: []transport.ToolDefinition{{Name: "get_pr_real", InputSchema: json.RawMessage(`{}`)}},
		Responses: map[string]json.RawMessage{
			"tools/call": json.RawMessage(`{"content":[{"type":"text","text":` + string(payloadJSON) + `}]}`),
		},
	}
	proj := map[string]*config.ProjectionConfig{"get_pr_real": {Alias: "get_pr"}}
	sc := config.ServerConfig{Name: "gh", Command: "fake-upstream", Projections: proj}
	configtest.WriteServer(t, dir, sc)
	srv.AddConnection(context.Background(), sc, fake)

	configResp := serve(t, srv, callTool("config", map[string]any{
		"action": "update_config", "server": "gh",
		"tools": map[string]any{"get_pr": map[string]any{"projection": map[string]any{"exclude": []string{"secret"}}}},
	}))
	if configText := toolResultText(t, configResp); strings.Contains(configText, "error") {
		t.Fatalf("update_config failed: %s", configText)
	}

	resp := serve(t, srv, callTool("gh__get_pr", map[string]any{}))
	if text := toolResultText(t, resp); strings.Contains(text, "hidden") {
		t.Errorf("server projection for alias should exclude secret field; got: %s", text)
	}
}

func TestAlias_reloadUpdatesAliases(t *testing.T) {
	tests := []struct {
		name              string
		initialProjection map[string]*config.ProjectionConfig
		wantGoneAfter     string
	}{
		{
			name:              "server had no inline projections at startup",
			initialProjection: nil,
			wantGoneAfter:     "gh.list_pull_requests",
		},
		{
			name:              "server had an inline projection alias at startup",
			initialProjection: map[string]*config.ProjectionConfig{"list_pull_requests": {Alias: "old_alias"}},
			wantGoneAfter:     "gh.old_alias",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			srv := newTestServer(t, server.Params{ConfigDir: dir})
			t.Cleanup(srv.Close)

			configtest.WriteServer(t, dir, config.ServerConfig{Name: "gh", Command: "run"})

			fake := fakeConn("list_pull_requests")
			srv.AddConnection(
				context.Background(),
				config.ServerConfig{Name: "gh", Command: "run", Projections: tt.initialProjection},
				fake,
			)

			configtest.WriteProjections(t, dir, configtest.ProjectionFile{
				ServerName: "gh",
				Tools: map[string]*config.ProjectionConfig{
					"list_pull_requests": {
						Alias: "list_prs",
					},
				},
			})
			serve(t, srv, callTool("config", map[string]any{"action": "reload"}))

			names := listNames(t, srv)
			if !names["gh__list_prs"] {
				t.Errorf("alias should appear after reload, got: %v", names)
			}
			if names[tt.wantGoneAfter] {
				t.Errorf("%s should not appear after reload, got: %v", tt.wantGoneAfter, names)
			}
		})
	}
}

func TestAlias_toonFormatDoesNotExposeRealToolName(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.ResponseFormat = "toon"
	srv := newTestServer(t, server.Params{Config: cfg})
	t.Cleanup(srv.Close)

	fake := fakeConnWithResp("list_pull_requests")
	proj := map[string]*config.ProjectionConfig{"list_pull_requests": {Alias: "list_prs"}}
	srv.AddConnection(context.Background(), config.ServerConfig{Name: "gh", Projections: proj}, fake)

	resp := serve(t, srv, callTool("gh__list_prs", map[string]any{}))
	text := toolResultText(t, resp)
	if strings.Contains(text, "list_pull_requests") {
		t.Errorf("TOON output should not expose real tool name, got: %s", text)
	}
}

func TestAlias_setProjectionPreservesAliasOnReload(t *testing.T) {
	dir := t.TempDir()
	srv := newTestServer(t, server.Params{ConfigDir: dir})
	t.Cleanup(srv.Close)

	fake := fakeConn("get_pr")
	proj := map[string]*config.ProjectionConfig{"get_pr": {Alias: "pr"}}
	sc := config.ServerConfig{Name: "gh", Command: "fake-upstream", Projections: proj}
	configtest.WriteServer(t, dir, sc)
	srv.AddConnection(context.Background(), sc, fake)

	resp := serve(t, srv, callTool("config", map[string]any{
		"action": "update_config", "server": "gh",
		"tools": map[string]any{"pr": map[string]any{"projection": map[string]any{"exclude": []string{"body"}}}},
	}))
	if text := toolResultText(t, resp); strings.Contains(text, "error") {
		t.Fatalf("update_config failed: %s", text)
	}
	if live := srv.LiveProjection("gh", "get_pr"); live == nil || live.Alias != "pr" || len(live.Exclude) != 1 {
		t.Errorf("live rule = %+v, want the saved rule with its alias kept", live)
	}

	serve(t, srv, callTool("config", map[string]any{"action": "reload"}))

	names := listNames(t, srv)
	if !names["gh__pr"] {
		t.Errorf("alias should survive update_config+reload, got: %v", names)
	}
	if names["gh__get_pr"] {
		t.Errorf("real name should not reappear after update_config+reload, got: %v", names)
	}
}

func TestAlias_refusesAnAliasThatIsAnotherToolsName(t *testing.T) {
	const settings = "projections: {list_issues: {alias: issues}, create_issue: {exclude: [x]}}\n"
	cases := map[string]struct{ tools, holder string }{
		"the server's name for it": {`"delete_issue":{"projection":{"alias":"create_issue"}}`, "create_issue"},
		"its alias":                {`"delete_issue":{"projection":{"alias":"issues"}}`, "list_issues"},
		"an alias in the same request": {
			`"create_issue":{"projection":{"alias":"new"}},"delete_issue":{"projection":{"alias":"new"}}`,
			"delete_issue",
		},
	}
	for name, tc := range cases {
		for state, newServer := range trackersOf(settings) {
			t.Run(name+", "+state, func(t *testing.T) {
				tr := newServer(t)
				before := tr.file()

				text := tr.refusal(`{"action":"update_config","server":"tracker","tools":{` + tc.tools + `}}`)

				if !strings.Contains(text, tc.holder+" has that name") || tr.file() != before {
					t.Errorf("error = %q, want it to name %s and save nothing; file:\n%s", text, tc.holder, tr.file())
				}
			})
		}
	}
}

func TestAlias_twoToolsCanSwapAliasesInOneRequest(t *testing.T) {
	for state, newServer := range trackersOf("projections: {list_issues: {alias: a}, create_issue: {alias: b}}\n") {
		t.Run(state, func(t *testing.T) {
			tr := newServer(t)

			tr.mustConfig(`{"action":"update_config","server":"tracker",
				"tools":{"a":{"projection":{"alias":"b"}},"b":{"projection":{"alias":"a"}}}}`)

			for name, want := range map[string]string{"list_issues": "b", "create_issue": "a"} {
				got := tr.settings(`{"action":"get_config","server":"tracker","tool":"` + name + `"}`).Tools
				if _, ok := got[want]; !ok {
					t.Errorf("%s = %v, want it named %s", name, got, want)
				}
			}
		})
	}
}

func TestAlias_onlyNullOrAnEmptyAliasGivesAnAliasedToolItsOwnNameBack(t *testing.T) {
	cases := map[string]struct{ rule, wantTool, wantRule string }{
		"a rule without alias": {`{"exclude":["body"]}`, "issues", `{"alias":"issues","exclude":["body"]}`},
		"an empty alias":       {`{"exclude":["body"],"alias":""}`, "list_issues", `{"exclude":["body"]}`},
		"null":                 {`null`, "list_issues", ""},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			tr := newTracker(t, "command: fake\nprojections: {list_issues: {alias: issues, exclude: [url]}}\n")

			reply := tr.mustConfig(
				`{"action":"update_config","server":"tracker","tools":{"issues":{"projection":` + tc.rule + `}}}`,
			)

			projection := ""
			if tc.wantRule != "" {
				projection = `,"projection":` + tc.wantRule
			}
			tr.assertJSON("reply", reply, `{"ok":true,"server":"tracker",
				"tools":{"`+tc.wantTool+`":{"permission":"enabled","read_only":true`+projection+`}}}`)
			tr.assertServes(tc.wantTool, "create_issue", "delete_issue")
		})
	}
}

func TestAlias_beforeTheServerConnectsAToolCanTakeANameTheRequestFrees(t *testing.T) {
	tr := newDisconnectedTracker(t, "projections: {issues: {exclude: [x]}, list_issues: {exclude: [url]}}\n")

	tr.mustConfig(`{"action":"update_config","server":"tracker","tools":{
		"issues":{"projection":null},"list_issues":{"projection":{"alias":"issues"}}}}`)

	got := tr.settings(`{"action":"get_config","server":"tracker"}`).Tools
	want := map[string]toolSettings{"issues": {Projection: &config.ProjectionConfig{Alias: "issues"}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("tools = %+v, want only list_issues, named issues", got)
	}
}
