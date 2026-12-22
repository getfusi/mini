//go:build test

package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
	"github.com/getfusi/mini/internal/server"
	"github.com/getfusi/mini/internal/testutil"
	"github.com/getfusi/mini/internal/transport"
)

const trackerSession = "cccccccc-cccc-cccc-cccc-000000000010"

type serverSettings struct {
	Server             string                              `json:"server"`
	NewTools           string                              `json:"new_tools"`
	Tools              map[string]toolSettings             `json:"tools"`
	SessionProjections map[string]*config.ProjectionConfig `json:"session_projections"`
	Note               string                              `json:"note"`
}

type toolSettings struct {
	Permission string                   `json:"permission"`
	ReadOnly   *bool                    `json:"read_only"`
	Projection *config.ProjectionConfig `json:"projection"`
}

// tracker is a connected server named tracker, driven by one agent session.
type tracker struct {
	t    *testing.T
	srv  *server.Server
	path string
}

var trackerTools = []transport.ToolDefinition{
	{Name: "list_issues", Annotations: json.RawMessage(`{"readOnlyHint":true}`)},
	{Name: "create_issue", Annotations: json.RawMessage(`{"readOnlyHint":false}`)},
	{Name: "delete_issue"},
}

func newTracker(t *testing.T, fileYAML string) tracker {
	t.Helper()
	srv := newTestServer(t, server.Params{})
	tr := tracker{t: t, srv: srv, path: config.ServerPath(srv.ConfigDir(), "tracker")}
	testutil.WriteFile(t, tr.path, fileYAML)
	sc, err := config.LoadServer(srv.ConfigDir(), "tracker")
	if err != nil {
		t.Fatal(err)
	}
	conn := &transport.FakeConnection{Responses: map[string]json.RawMessage{
		"tools/call": json.RawMessage(textResult(`{"id":1,"body":"b","url":"u"}`)),
	}}
	for _, def := range trackerTools {
		def.InputSchema = json.RawMessage(`{"type":"object"}`)
		conn.Tools = append(conn.Tools, def)
	}
	if err := srv.AddConnection(t.Context(), sc, conn); err != nil {
		t.Fatal(err)
	}
	tr.startSession()
	return tr
}

// newDisconnectedTracker waits for a login, so mini has never seen its tools.
func newDisconnectedTracker(t *testing.T, settingsYAML string) tracker {
	t.Helper()
	upstream := httptest.NewServer(http.HandlerFunc(requireBearer))
	t.Cleanup(upstream.Close)
	srv := newTestServer(t, server.Params{})
	tr := tracker{t: t, srv: srv, path: config.ServerPath(srv.ConfigDir(), "tracker")}
	testutil.WriteFile(t, tr.path, "transport: http\nurl: "+upstream.URL+"\n"+settingsYAML)
	sc, err := config.LoadServer(srv.ConfigDir(), "tracker")
	if err != nil {
		t.Fatal(err)
	}
	srv.ConnectUpstreams([]config.ServerConfig{sc})
	srv.WaitForOpenLoops()
	tr.startSession()
	return tr
}

// trackersOf gives the same settings to a server whose tools mini knows and to one it hasn't connected to.
func trackersOf(settingsYAML string) map[string]func(*testing.T) tracker {
	return map[string]func(*testing.T) tracker{
		"connected":    func(t *testing.T) tracker { return newTracker(t, "command: fake\n"+settingsYAML) },
		"disconnected": func(t *testing.T) tracker { return newDisconnectedTracker(t, settingsYAML) },
	}
}

func (tr tracker) startSession() {
	postMCP(postMCPParams{T: tr.t, Server: tr.srv, SessionID: trackerSession, Msg: initMsg()})
}

func (tr tracker) call(tool, argsJSON string) (text string, failed bool) {
	tr.t.Helper()
	resp := postMCP(postMCPParams{T: tr.t, Server: tr.srv, SessionID: trackerSession, Msg: map[string]any{
		"jsonrpc": transport.JsonRPCVersion, "id": 7, "method": "tools/call",
		"params": map[string]any{"name": tool, "arguments": json.RawMessage(argsJSON)},
	}})
	result, _ := resp["result"].(map[string]any)
	return toolResultText(tr.t, resp), result["isError"] == true
}

func (tr tracker) mustConfig(argsJSON string) string {
	tr.t.Helper()
	text, failed := tr.call("config", argsJSON)
	if failed {
		tr.t.Fatalf("config %s failed: %s", argsJSON, text)
	}
	return text
}

func (tr tracker) refusal(argsJSON string) string {
	tr.t.Helper()
	text, failed := tr.call("config", argsJSON)
	if !failed {
		tr.t.Fatalf("config %s = %s, want an error", argsJSON, text)
	}
	return text
}

func (tr tracker) settings(argsJSON string) serverSettings {
	tr.t.Helper()
	var settings serverSettings
	if err := json.Unmarshal([]byte(tr.mustConfig(argsJSON)), &settings); err != nil {
		tr.t.Fatal(err)
	}
	return settings
}

func (tr tracker) file() string { return string(testutil.ReadFile(tr.t, tr.path)) }

func (tr tracker) assertJSON(what, got, want string) {
	tr.t.Helper()
	var gotValue, wantValue any
	if err := json.Unmarshal([]byte(got), &gotValue); err != nil {
		tr.t.Fatalf("%s is not JSON: %s", what, got)
	}
	if err := json.Unmarshal([]byte(want), &wantValue); err != nil {
		tr.t.Fatal(err)
	}
	if !reflect.DeepEqual(gotValue, wantValue) {
		tr.t.Errorf("%s =\n%s\nwant\n%s", what, got, want)
	}
}

func TestGetConfig_reportsEachToolsSettingsAndThisSessionsTrials(t *testing.T) {
	tr := newTracker(t, `command: fake
permissions: {hidden: [Delete_Issue, retired]}
projections:
  list_issues: {alias: issues, exclude: [url]}
  gone: {exclude: [x]}
  "*": {string_limits: {body: 100}}
`)
	addEdgeConn(addConnectionParams{
		T: t, Server: tr.srv, Connection: fakeConn("search", "drop"),
		Config: config.ServerConfig{Name: "notes", Permissions: &config.PermissionsConfig{Hidden: []string{"drop"}}},
	})
	for _, trial := range []string{
		`"server":"tracker","tools":{"issues":{"projection":{"include_only":["id"]}}}`,
		`"server":"tracker","tools":{"create_issue":{"projection":{"include_only":["id"]}}}`,
		`"server":"tracker","tools":{"create_issue":{"projection":null}}`,
		`"server":"notes","tools":{"search":{"projection":{"include_only":["id"]}}}`,
	} {
		tr.mustConfig(`{"action":"update_config","session_only":true,` + trial + `}`)
	}

	tr.assertJSON("get_config", tr.mustConfig(`{"action":"get_config","server":"TRACKER"}`), `{
		"server": "tracker", "new_tools": "enabled",
		"tools": {
			"issues":       {"permission":"enabled","read_only":true,"projection":{"alias":"issues","exclude":["url"]}},
			"create_issue": {"permission":"enabled","read_only":false},
			"delete_issue": {"permission":"disabled"},
			"*":            {"projection":{"string_limits":{"body":100}}}
		},
		"session_projections": {"issues":{"include_only":["id"]}}
	}`)
}

func TestGetConfig_narrowsToOneToolByAnyOfItsNames(t *testing.T) {
	tr := newTracker(t, "command: fake\nprojections: {list_issues: {alias: issues, exclude: [url]}}\n")
	tr.mustConfig(`{"action":"update_config","server":"tracker","session_only":true,
		"tools":{"create_issue":{"projection":{"exclude":["body"]}}}}`)
	want := `{"server":"tracker","new_tools":"enabled",
		"tools":{"issues":{"permission":"enabled","read_only":true,"projection":{"alias":"issues","exclude":["url"]}}}}`

	for _, name := range []string{"issues", "list_issues", "tracker__issues", "mcp__mini__tracker__issues"} {
		got := tr.mustConfig(`{"action":"get_config","server":"tracker","tool":"` + name + `"}`)
		tr.assertJSON("get_config of "+name, got, want)
	}

	if text := tr.refusal(`{"action":"get_config","server":"tracker","tool":"list_isues"}`); !strings.Contains(
		text,
		`"list_isues"`,
	) {
		t.Errorf("a misspelled tool = %q, want an error naming it", text)
	}
}

func TestGetConfig_aServerThatNeverConnectedReturnsWhatItsFileSays(t *testing.T) {
	tr := newDisconnectedTracker(t, `permissions: {new_tools: hidden, visible: [List_Issues]}
projections: {list_issues: {alias: issues, exclude: [url]}}
`)

	got := tr.settings(`{"action":"get_config","server":"tracker"}`)

	if !strings.Contains(got.Note, "isn't connected") {
		t.Errorf("note = %q, want it to say the tools aren't known", got.Note)
	}
	want := map[string]toolSettings{"issues": {
		Permission: "enabled", Projection: &config.ProjectionConfig{Alias: "issues", Exclude: []string{"url"}},
	}}
	if got.NewTools != "disabled" || !reflect.DeepEqual(got.Tools, want) {
		t.Errorf("settings = %+v, want new tools disabled and %+v", got, want)
	}
	one := tr.settings(`{"action":"get_config","server":"tracker","tool":"create_issue"}`)
	if len(one.Tools) != 0 || one.Note != got.Note {
		t.Errorf("a tool the file doesn't name = %+v, want no settings and the same note", one)
	}
}

func TestConfigSettings_aServerTurnedOffSaysSo(t *testing.T) {
	tr := newTracker(t, "command: fake\n")
	testutil.WriteFile(t, tr.path, "command: fake\nenabled: false\n")
	tr.mustConfig(`{"action":"reload"}`)

	const rule = `"server":"tracker","tools":{"list_isues":{"projection":{"exclude":["x"]}}}}`
	replies := map[string]string{
		"get_config's note":     tr.settings(`{"action":"get_config","server":"tracker"}`).Note,
		"a refused permission":  tr.refusal(`{"action":"update_config","server":"tracker","new_tools":"disabled"}`),
		"a trial's note":        tr.settings(`{"action":"update_config","session_only":true,` + rule).Note,
		"a saved change's note": tr.settings(`{"action":"update_config",` + rule).Note,
	}

	for name, text := range replies {
		if !strings.Contains(text, "turned off") {
			t.Errorf("%s = %q, want it to say tracker is turned off", name, text)
		}
	}
}

func TestGetConfig_anAliasTheServerCantUseNamesNoTool(t *testing.T) {
	cases := map[string]struct{ projections, askedFor, unusable string }{
		"another tool has the name": {
			projections: "{list_issues: {alias: create_issue, exclude: [a]}, create_issue: {exclude: [b]}}",
			askedFor:    "create_issue",
		},
		"two tools claim it": {
			projections: "{list_issues: {alias: dup, exclude: [a]}, create_issue: {alias: dup, exclude: [b]}}",
			askedFor:    "create_issue", unusable: "dup",
		},
	}
	for name, tc := range cases {
		for state, newServer := range trackersOf("projections: " + tc.projections + "\n") {
			t.Run(name+", "+state, func(t *testing.T) {
				tr := newServer(t)
				if tc.unusable != "" {
					text, _ := tr.call("config", `{"action":"get_config","server":"tracker","tool":"`+tc.unusable+`"}`)
					if strings.Contains(text, "exclude") {
						t.Errorf("get_config of %s = %s, want no tool's rule", tc.unusable, text)
					}
				}

				tr.mustConfig(`{"action":"update_config","server":"tracker",
					"tools":{"` + tc.askedFor + `":{"projection":{"exclude":["c"]}}}}`)

				got := tr.settings(`{"action":"get_config","server":"tracker"}`).Tools
				for tool, want := range map[string]string{"list_issues": "a", tc.askedFor: "c"} {
					if rule := got[tool].Projection; rule == nil || !reflect.DeepEqual(rule.Exclude, []string{want}) {
						t.Errorf("%s has rule %+v, want its own, which excludes %s", tool, rule, want)
					}
				}
			})
		}
	}
}

func TestConfigSettings_aMissingOrUnknownServerIsAnErrorThatListsTheServers(t *testing.T) {
	tr := newTracker(t, "command: fake\n")
	configtest.WriteServer(t, tr.srv.ConfigDir(), config.ServerConfig{Name: "notes", Command: "run"})
	for _, args := range []string{
		`{"action":"get_config"}`,
		`{"action":"get_config","server":"nope"}`,
		`{"action":"update_config","new_tools":"disabled"}`,
		`{"action":"update_config","server":"nope","new_tools":"disabled"}`,
	} {
		if text := tr.refusal(args); !strings.Contains(text, "notes, tracker") {
			t.Errorf("config %s = %q, want the configured servers' names", args, text)
		}
	}
}

func TestConfigSettings_neverReturnTheFilesSecrets(t *testing.T) {
	const secret = "s3cr3t"
	requests := map[string]string{
		"get_config": `{"action":"get_config","server":"tracker"}`,
		"a save":     `{"action":"update_config","server":"tracker","tools":{"list_issues":{"projection":{"exclude":["x"]}}}}`,
		"a refusal":  `{"action":"update_config","server":"tracker","tools":{"nope":{"permission":"disabled"}}}`,
	}
	t.Run("in a file that loads", func(t *testing.T) {
		tr := newTracker(t, "# s3cr3t\nurl: https://x.example/mcp?key=s3cr3t\nheaders: {Authorization: s3cr3t}\n"+
			"env: [TOKEN=s3cr3t]\nauth: {type: bearer, token: s3cr3t}\n")
		for name, request := range requests {
			if text, _ := tr.call("config", request); strings.Contains(text, secret) {
				t.Errorf("%s returned the secret: %s", name, text)
			}
		}
	})
	mistakes := map[string]struct{ line, want string }{
		"headers":     {`headers: "\ns3cr3t"`, "cannot unmarshal"},
		"projections": {`projections: {list_issues: s3cr3t}`, "cannot unmarshal"},
		"a type tag":  {`args: [!!int s3cr3t]`, "cannot decode"},
		"a tag":       {`headers: !s3cr3t`, "cannot unmarshal into map[string]string"},
		"a !! tag":    {`headers: !!s3cr3t x`, "cannot unmarshal into map[string]string"},
		"a string":    {`headers: s3cr3t`, "cannot unmarshal !!str into map[string]string"},
	}
	for field, mistake := range mistakes {
		t.Run("in a file whose mistake is the secret in "+field, func(t *testing.T) {
			tr := newTracker(t, "command: fake\n")
			testutil.WriteFile(t, tr.path, "command: fake\n"+mistake.line+"\n")
			for name, request := range requests {
				text := tr.refusal(request)
				if strings.Contains(text, secret) || !strings.Contains(text, mistake.want) {
					t.Errorf("%s = %q, want it to say the file doesn't parse, without the secret", name, text)
				}
			}
		})
	}
}
