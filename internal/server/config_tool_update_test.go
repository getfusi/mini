//go:build test

package server_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/testutil"
)

func (tr tracker) assertServes(want ...string) {
	tr.t.Helper()
	got := make(map[string]bool)
	for _, name := range toolNames(toolsList(tr.t, tr.srv)) {
		if tool, ok := strings.CutPrefix(name, "tracker__"); ok {
			got[tool] = true
		}
	}
	for _, name := range want {
		if !got[name] {
			tr.t.Errorf("agents see %v, want %s among them", got, name)
		}
	}
	if len(got) != len(want) {
		tr.t.Errorf("agents see %v, want only %v", got, want)
	}
}

func (tr tracker) assertListIssuesReturns(want string) {
	tr.t.Helper()
	text, _ := tr.call("tracker__list_issues", `{}`)
	data := parseProxyEnvelope(tr.t, text).Data
	delete(data, "__mini")
	got, err := json.Marshal(data)
	if err != nil {
		tr.t.Fatal(err)
	}
	tr.assertJSON("list_issues", string(got), want)
}

const turnedOnNote = `"note":"some apps load a chat's tools only when it starts; ` +
	`if a tool turned on here isn't in your tool list, tell the user to start a new chat to use it"`

func TestUpdateConfig_changesOnlyWhatTheRequestNames(t *testing.T) {
	tr := newTracker(t, `# mine
command: fake
permissions: {tools: {delete_issue: disabled}} # risky
projections:
  list_issues: {exclude: [url]}
  delete_issue: {exclude: [x]} # keep
`)

	reply := tr.mustConfig(`{"action":"update_config","server":"tracker","tools":{
		"create_issue":{"permission":"disabled"},
		"tracker__delete_issue":{"permission":"enabled"},
		"list_issues":{"permission":"enabled","projection":{"exclude":["body"]}}}}`)

	tr.assertJSON("reply", reply, `{"ok":true,"server":"tracker","tools":{
		"create_issue":{"permission":"disabled","read_only":false},
		"delete_issue":{"permission":"enabled","projection":{"exclude":["x"]}},
		"list_issues":{"permission":"enabled","read_only":true,"projection":{"exclude":["body"]}}},`+turnedOnNote+`}`)
	tr.assertServes("list_issues", "delete_issue")
	tr.assertListIssuesReturns(`{"id":1,"url":"u"}`)
	for _, want := range []string{"# mine", "delete_issue: {exclude: [x]} # keep", "permissions: {tools: {delete_issue: enabled, create_issue: disabled}} # risky"} {
		if !strings.Contains(tr.file(), want) {
			t.Errorf("file lacks %q:\n%s", want, tr.file())
		}
	}
}

func TestUpdateConfig_getConfigsAnswerSentBackChangesNothing(t *testing.T) {
	const projections = `projections:
  list_issues: {alias: issues, exclude: [url]}
  gone: {exclude: [x]}   # by hand
  "*": {strip_markup: true}
  create_issue: {alias: clash}
  delete_issue: {alias: clash}
`
	files := map[string]string{
		"tools disabled": "permissions: {tools: {Delete_Issue: disabled, create_issue: enabled, retired: disabled}}\n" +
			projections,
		"new tools disabled": "permissions:\n  new_tools: disabled\n  tools: {list_issues: enabled,   retired: enabled}\n" +
			projections,
		"no permissions": projections,
	}
	for name, settings := range files {
		for state, newServer := range trackersOf(settings) {
			t.Run(name+", "+state, func(t *testing.T) {
				tr := newServer(t)
				before := tr.file()
				var answer map[string]json.RawMessage
				if err := json.Unmarshal(
					[]byte(tr.mustConfig(`{"action":"get_config","server":"tracker"}`)), &answer,
				); err != nil {
					t.Fatal(err)
				}

				reply := tr.mustConfig(`{"action":"update_config","server":` + string(answer["server"]) +
					`,"new_tools":` + string(answer["new_tools"]) + `,"tools":` + string(answer["tools"]) + `}`)

				if after := tr.file(); after != before || !strings.Contains(reply, "already had") {
					t.Errorf("reply %s, file =\n%s\nwant it unchanged:\n%s", reply, after, before)
				}
			})
		}
	}
}

func TestUpdateConfig_keepingNewToolsOffLeavesTodaysToolsAsTheyAre(t *testing.T) {
	tr := newTracker(t, "command: fake\npermissions: {tools: {delete_issue: disabled}}\n")

	reply := tr.mustConfig(`{"action":"update_config","server":"tracker","new_tools":"disabled",
		"tools":{"create_issue":{"permission":"disabled"},"delete_issue":{"permission":"disabled"},
			"list_issues":{"permission":"enabled"}}}`)

	tr.assertJSON("reply", reply, `{"ok":true,"server":"tracker","new_tools":"disabled","tools":{
		"create_issue":{"permission":"disabled","read_only":false},
		"delete_issue":{"permission":"disabled"},
		"list_issues":{"permission":"enabled","read_only":true}}}`)
	tr.assertServes("list_issues")
}

func TestUpdateConfig_keepsAnEditMadeByHandSinceTheAgentRead(t *testing.T) {
	tr := newTracker(t, "command: fake\n")
	tr.mustConfig(`{"action":"get_config","server":"tracker"}`)
	testutil.WriteFile(t, tr.path, "command: fake\npermissions: {tools: {delete_issue: disabled}}\n")

	tr.mustConfig(`{"action":"update_config","server":"tracker","tools":{"create_issue":{"permission":"disabled"}}}`)

	tr.assertServes("list_issues")
}

func TestUpdateConfig_aRequestWithOneMistakeSavesNothing(t *testing.T) {
	// Each request also makes a valid change, to show that it isn't saved either.
	cases := map[string]struct{ fields, want string }{
		"misspelled tool": {
			`"tools":{"list_isues":{"permission":"disabled"},"list_issues":{"permission":"disabled"}}`,
			`"list_isues"`,
		},
		"unknown field":      {`"tool":"x","new_tools":"disabled"`, `"tool"`},
		"unknown tool field": {`"new_tools":"disabled","tools":{"list_issues":{"enabled":false}}`, `"enabled"`},
		"unknown rule option": {
			`"new_tools":"disabled","tools":{"list_issues":{"projection":{"exlude":["x"]}}}`,
			`"exlude"`,
		},
		"a permission not built": {
			`"new_tools":"disabled","tools":{"list_issues":{"permission":"approval"}}`,
			"enabled or disabled",
		},
		"a null permission": {
			`"new_tools":"disabled","tools":{"list_issues":{"permission":null}}`,
			"enabled or disabled",
		},
		"an empty new_tools": {
			`"new_tools":"","tools":{"list_issues":{"permission":"disabled"}}`,
			"enabled or disabled",
		},
		"a path in a limit": {
			`"new_tools":"disabled","tools":{"list_issues":{"projection":{"text_limits":{"issues[].body":9}}}}`,
			"plain field name",
		},
		"an index in exclude": {
			`"new_tools":"disabled","tools":{"list_issues":{"projection":{"exclude":["a[0].b"]}}}`,
			`"a[0].b"`,
		},
		"an alias no tool can have": {
			`"new_tools":"disabled","tools":{"list_issues":{"projection":{"alias":"my issues"}}}`,
			`"my issues"`,
		},
		"an unsupported format": {
			`"new_tools":"disabled","tools":{"list_issues":{"projection":{"format":"mini"}}}`,
			"toon",
		},
		"one tool named twice": {
			`"tools":{"list_issues":{"permission":"disabled"},"tracker__list_issues":{"permission":"enabled"}}`,
			"same tool",
		},
		"a permission for *": {
			`"new_tools":"disabled","tools":{"*":{"permission":"disabled"}}`,
			"only a projection",
		},
		"a new rule for a tool that's gone": {
			`"new_tools":"disabled","tools":{"gone":{"projection":{"exclude":["y"]}}}`, `"gone"`,
		},
		"removing the rule of a misspelled tool": {
			`"new_tools":"disabled","tools":{"gnoe":{"projection":null}}`, `"gnoe"`,
		},
		"an alias for *": {
			`"new_tools":"disabled","tools":{"*":{"projection":{"alias":"every"}}}`,
			"one tool",
		},
		"an alias for one session": {
			`"session_only":true,"tools":{"list_issues":{"projection":{"alias":"issues"}}}`,
			"alias",
		},
		"a session_only that isn't a boolean": {
			`"session_only":"true","tools":{"list_issues":{"projection":{"exclude":["x"]}}}`, "true or false",
		},
		"a misspelled tool for one session": {
			`"session_only":true,"tools":{"list_isues":{"projection":{"exclude":["x"]}}}`, `"list_isues"`,
		},
		"nothing to change": {`"session_only":false`, "tools or new_tools"},
		"a permission for one session": {
			`"session_only":true,"tools":{"list_issues":{"permission":"disabled"}}`,
			"session_only",
		},
		"new_tools for one session": {`"session_only":true,"new_tools":"disabled"`, "session_only"},
		"a * projection for one session": {
			`"session_only":true,"tools":{"*":{"projection":{"exclude":["x"]}}}`,
			"one tool",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			tr := newTracker(t, "command: fake\nprojections: {gone: {exclude: [x]}}\n")
			before := tr.file()

			text := tr.refusal(`{"action":"update_config","server":"tracker",` + tc.fields + `}`)

			if !strings.Contains(text, tc.want) {
				t.Errorf("error = %q, want it to mention %s", text, tc.want)
			}
			if after := tr.file(); after != before {
				t.Errorf("file =\n%s\nwant it unchanged:\n%s", after, before)
			}
			tr.assertServes("list_issues", "create_issue", "delete_issue")
		})
	}
}

func TestUpdateConfig_refusesAToolNameInTheWrongCase(t *testing.T) {
	for _, permission := range []string{"enabled", "disabled"} {
		t.Run(permission, func(t *testing.T) {
			tr := newTracker(t, "command: fake\npermissions: {tools: {delete_issue: disabled}}\n")
			before := tr.file()

			text := tr.refusal(`{"action":"update_config","server":"tracker",
				"tools":{"DELETE_ISSUE":{"permission":"` + permission + `"}}}`)

			if !strings.Contains(text, `no tool "DELETE_ISSUE"`) || tr.file() != before {
				t.Errorf("error = %q, want it to name DELETE_ISSUE and save nothing; file:\n%s", text, tr.file())
			}
		})
	}
}

func TestUpdateConfig_enablesAToolTheServerNoLongerListsAndRemovesItsRule(t *testing.T) {
	tr := newTracker(
		t,
		"command: fake\npermissions: {tools: {retired: disabled}}\nprojections: {gone: {exclude: [x]}}\n",
	)

	reply := tr.mustConfig(`{"action":"update_config","server":"tracker",
		"tools":{"retired":{"permission":"enabled"},"gone":{"projection":null}}}`)

	tr.assertJSON("reply", reply, `{"ok":true,"server":"tracker","tools":{"retired":{},"gone":{}}}`)
	if got := tr.file(); got != "command: fake\npermissions: {tools: {retired: enabled}}\n" {
		t.Errorf("file =\n%s\nwant retired enabled and gone's rule removed", got)
	}
}

func TestUpdateConfig_removesALeftoverRuleSavedUnderAWrongCaseName(t *testing.T) {
	tr := newTracker(t, "command: fake\nprojections: {List_Issues: {exclude: [x]}, list_issues: {exclude: [url]}}\n")

	tr.mustConfig(`{"action":"update_config","server":"tracker","tools":{"List_Issues":{"projection":null}}}`)

	if got := tr.file(); got != "command: fake\nprojections: {list_issues: {exclude: [url]}}\n" {
		t.Errorf("file =\n%s\nwant only List_Issues' rule removed", got)
	}
}

func TestUpdateConfig_beforeTheServerConnects(t *testing.T) {
	tr := newDisconnectedTracker(t, "permissions: {tools: {delete_issue: disabled}}\n")
	before := tr.file()

	for _, fields := range []string{
		`"tools":{"create_issue":{"permission":"disabled"}}`,
		`"tools":{"create_issue":{"permission":"enabled"}}`,
		`"tools":{"delete_issue":{"permission":"enabled"}}`,
		`"new_tools":"disabled"`,
	} {
		text := tr.refusal(`{"action":"update_config","server":"tracker",` + fields + `}`)
		if !strings.Contains(text, "once it connects") || tr.file() != before {
			t.Errorf("%s = %q, want it refused until the server connects; file:\n%s", fields, text, tr.file())
		}
	}

	reply := tr.mustConfig(`{"action":"update_config","server":"tracker",
		"tools":{"tracker__list_issues":{"projection":{"alias":"issues"}}}}`)
	const note = `"note":"tracker isn't connected, so its tools aren't known yet; the tool names weren't checked"`
	tr.assertJSON("reply", reply,
		`{"ok":true,"server":"tracker","tools":{"issues":{"projection":{"alias":"issues"}}},`+note+`}`)
	trial := tr.mustConfig(`{"action":"update_config","server":"tracker","session_only":true,
		"tools":{"list_isues":{"projection":{"exclude":["x"]}}}}`)
	tr.assertJSON("trial", trial,
		`{"ok":true,"server":"tracker","session_projections":{"list_isues":{"exclude":["x"]}},`+note+`}`)
	if tr.srv.LiveProjection("tracker", "list_issues") == nil {
		t.Error("a projection for a server that isn't connected was not saved under the tool's own name")
	}
}

func TestUpdateConfig_doesntSayNamesWereUncheckedWhenTheSaveRestartsTheServer(t *testing.T) {
	tr := newTracker(t, "command: fake\n")
	testutil.WriteFile(t, tr.path, "command: mini-test-no-such-command\n")

	reply := tr.mustConfig(
		`{"action":"update_config","server":"tracker","tools":{"list_issues":{"permission":"disabled"}}}`,
	)

	tr.assertJSON("reply", reply, `{"ok":true,"server":"tracker","tools":{"list_issues":{"permission":"disabled"}}}`)
}

func TestUpdateConfig_aSavedRuleReplacesThisSessionsTrial(t *testing.T) {
	const trial = `{"action":"update_config","server":"tracker","session_only":true,
		"tools":{"list_issues":{"projection":{"include_only":["id"]}}}}`
	save := func(rule string) string {
		return `{"action":"update_config","server":"tracker","tools":{"list_issues":{"projection":` + rule + `}}}`
	}
	cases := map[string]struct{ saved, request, want string }{
		"a new rule": {"", save(`{"exclude":["url"]}`), `{"id":1,"body":"b"}`},
		"the rule the file already holds": {
			"projections: {list_issues: {exclude: [url]}}\n",
			save(`{"exclude":["url"]}`),
			`{"id":1,"body":"b"}`,
		},
		"no rule": {
			"projections: {list_issues: {exclude: [url]}}\n",
			save(`null`),
			`{"id":1,"body":"b","url":"u"}`,
		},
		"only a permission, which keeps the trial": {
			"",
			`{"action":"update_config","server":"tracker","tools":{"list_issues":{"permission":"enabled"}}}`,
			`{"id":1}`,
		},
		"the trial ended without a save": {
			"projections: {list_issues: {exclude: [url]}}\n",
			`{"action":"update_config","server":"tracker","session_only":true,"tools":{"list_issues":{"projection":null}}}`,
			`{"id":1,"body":"b"}`,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			tr := newTracker(t, "command: fake\n"+tc.saved)
			before := tr.file()
			tr.mustConfig(trial)
			tr.assertListIssuesReturns(`{"id":1}`)
			if after := tr.file(); after != before {
				t.Errorf("the trial changed the file:\n%s", after)
			}

			tr.mustConfig(tc.request)

			tr.assertListIssuesReturns(tc.want)
		})
	}
}

func TestUpdateConfig_aFailedSaveKeepsTheLiveRuleAndSessionOnlyStillApplies(t *testing.T) {
	cases := map[string]func(t *testing.T, path string){
		"broken projections": func(t *testing.T, path string) {
			testutil.WriteFile(t, path, "command: fake\nprojections: {list_issues: {include_only: 5}}\n")
		},
		"broken server file": func(t *testing.T, path string) { testutil.WriteFile(t, path, "command: [unclosed\n") },
		"missing server file": func(t *testing.T, path string) {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
		},
		"unwritable servers directory": func(t *testing.T, path string) {
			dir := filepath.Dir(path)
			if err := os.Chmod(dir, 0o500); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(
				func() { os.Chmod(dir, 0o700) },
			) //nolint:errcheck // TempDir cleanup reports a directory it can't remove
		},
	}
	for name, breakFile := range cases {
		t.Run(name, func(t *testing.T) {
			tr := newTracker(t, "command: fake\nprojections: {list_issues: {include_only: [id]}}\n")
			breakFile(t, tr.path)
			before := serverFileText(t, tr.path)
			const rule = `"tools":{"list_issues":{"projection":{"include_only":["url"]}}}}`

			if text := tr.refusal(`{"action":"update_config","server":"tracker",` + rule); !strings.Contains(
				text,
				"session_only",
			) {
				t.Errorf("failed save = %q, want session_only advice", text)
			}
			if text := tr.refusal(
				`{"action":"update_config","server":"tracker","new_tools":"disabled"}`,
			); strings.Contains(text, "session_only") {
				t.Errorf("failed permission save = %q, want no session_only advice: it takes only projections", text)
			}
			tr.assertListIssuesReturns(`{"id":1}`)

			tr.mustConfig(`{"action":"update_config","server":"tracker","session_only":true,` + rule)
			tr.assertListIssuesReturns(`{"url":"u"}`)
			if after := serverFileText(t, tr.path); after != before {
				t.Errorf("server file = %q, want it untouched (%q)", after, before)
			}
		})
	}
}

func serverFileText(t *testing.T, path string) string {
	t.Helper()
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return "<missing>"
	}
	return string(testutil.ReadFile(t, path))
}

func TestUpdateConfig_theToolsSchemaTakesWhatGetConfigReturns(t *testing.T) {
	tr := newTracker(t, `command: fake
projections:
  list_issues: {alias: a, include_only: [b], exclude: [c], text_limits: {d: 1}, list_limits: {e: 1}, strip_markup: true, format: toon}
`)
	var schema struct {
		Properties struct {
			Tools struct {
				AdditionalProperties struct {
					Properties map[string]struct{ Properties map[string]any }
				}
			}
		}
	}
	encoded, err := json.Marshal(findTool(toolsList(t, tr.srv), "config")["inputSchema"])
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(encoded, &schema); err != nil {
		t.Fatal(err)
	}
	var answer struct{ Tools map[string]map[string]any }
	if err := json.Unmarshal([]byte(tr.mustConfig(`{"action":"get_config","server":"tracker"}`)), &answer); err != nil {
		t.Fatal(err)
	}

	fields := schema.Properties.Tools.AdditionalProperties.Properties
	for name := range answer.Tools["a"] {
		if _, ok := fields[name]; !ok {
			t.Errorf("get_config returns %s, which the tools schema refuses", name)
		}
	}
	rule, _ := answer.Tools["a"]["projection"].(map[string]any)
	if len(rule) != 7 {
		t.Fatalf("rule = %v, want every option set", rule)
	}
	for option := range rule {
		if _, ok := fields["projection"].Properties[option]; !ok {
			t.Errorf("a rule can hold %s, which the projection schema refuses", option)
		}
	}
}

func (e configToolEnv) connectFake(name string) {
	e.t.Helper()
	sc := config.ServerConfig{Name: name, Command: "run"}
	if err := e.srv.AddConnection(e.t.Context(), sc, fakeConn("ping")); err != nil {
		e.t.Fatal(err)
	}
}

func (e configToolEnv) setServerProjection(serverName, tool string) {
	e.t.Helper()
	text, failed := e.call(map[string]any{
		"action": "update_config", "server": serverName,
		"tools": map[string]any{tool: map[string]any{"projection": map[string]any{"exclude": []string{"x"}}}},
	})
	if failed {
		e.t.Fatalf("update_config(%s): %s", serverName, text)
	}
}
