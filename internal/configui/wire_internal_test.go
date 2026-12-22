//go:build test

package configui

import (
	"bytes"
	"encoding/json"
	"flag"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/testutil"
)

var updateWire = flag.Bool("update", false, "rewrite testdata/wire from the handlers")

// web/src/api/wire.test.ts types the page's API against these files, so tsc fails when a reply changes shape.
const wireDir = "testdata/wire/"

func TestWire_matchesWhatThePageIsTypedAgainst(t *testing.T) {
	files := wireReplies(t)
	files["enums.json"] = wireEnums(t)
	for name, data := range files {
		if *updateWire {
			testutil.WriteFileBytes(t, wireDir+name, data)
			continue
		}
		if want := testutil.ReadFile(t, wireDir+name); !bytes.Equal(want, data) {
			t.Errorf("%s%s is out of date; regenerate it with\n"+
				"  go test -tags test ./internal/configui -run TestWire -update\n"+
				"then fix what npm run --prefix web check reports", wireDir, name)
		}
	}
}

func TestWire_theServerReplyCarriesEveryField(t *testing.T) {
	var reply map[string]any
	if err := json.Unmarshal(wireReplies(t)["server.json"], &reply); err != nil {
		t.Fatal(err)
	}
	tools, _ := reply["tools"].([]any)
	if len(tools) == 0 {
		t.Fatalf("server.json has no tools: %v", reply)
	}
	tool, _ := tools[0].(map[string]any)
	for _, missing := range [][]string{missingKeys(reply, ServerView{}), missingKeys(tool, Tool{})} {
		if len(missing) > 0 {
			t.Errorf("fullView leaves %v empty, so the page isn't typed against them; set them in fullView", missing)
		}
	}
}

func fullView() ServerView {
	return ServerView{
		Name: "linear", State: StateConnecting, Host: "mcp.linear.app", ConfigFile: "/home/u/.mini/servers/linear.yaml",
		Retrying: true, MissingEnv: []string{"LINEAR_KEY"}, UnsetEnvRemedy: "export `LINEAR_KEY`",
		ShellProfileError: "couldn't run zsh", Untrusted: true, Unreadable: true,
		ConfigProblem: &ConfigProblem{
			OnlyTrimmingRules: true,
			Rule:              "list_issues",
			Detail:            "projection list_issues: bad format",
			UsesPrevious:      true,
		},
		Permissions: config.PermissionsConfig{
			NewTools: "disabled", Tools: map[string]config.Permission{"list_issues": "enabled"},
		},
		LastError: "connection refused", Command: "linear-mcp", CommandProblem: CommandNotOnPath,
		LoginRevoked: true, ToolCount: 1,
		Tools: []Tool{{
			Name: "list_issues", Title: "List issues", Description: "Lists issues.",
			Annotations:  json.RawMessage(`{"readOnlyHint":true}`),
			InputSchema:  json.RawMessage(`{"type":"object"}`),
			OutputSchema: json.RawMessage(`{"type":"object"}`),
			Permission:   "enabled",
		}},
	}
}

// bareView sets only what has no omitempty, so its reply carries just the keys the page can rely on.
func bareView() ServerView {
	return ServerView{Name: "bare", State: StateReady, Tools: []Tool{{Name: "bare_tool", Permission: "enabled"}}}
}

func wireReplies(t *testing.T) map[string][]byte {
	t.Helper()
	m := NewManager(fakeBackend{"linear": fullView(), "bare": bareView()}, clock.NewFake())
	t.Cleanup(m.Close)
	p := &page{t: t, m: m, clock: nil, base: ""}
	files := map[string][]byte{
		"apply_request.json": indented(t, ApplyRequest{
			NewTools: "disabled",
			Tools:    map[string]config.Permission{"list_issues": "enabled"},
			Remove:   []string{"old_tool"},
			Loaded: &config.PermissionsConfig{
				NewTools: "enabled", Tools: map[string]config.Permission{"old_tool": "disabled"},
			},
		}),
		"call_request.json": indented(t, CallRequest{Tool: "getData", Arguments: json.RawMessage(`{"id":1}`)}),
	}
	session := request{
		method: http.MethodPost,
		path:   "/api/session",
		body:   `{"entry":"` + p.open("linear") + `"}`,
		edit:   nil,
	}
	files["session.json"] = withoutBearer(t, p.indentedReply(session, http.StatusOK))
	for _, r := range wireRequests(files) {
		files[r.file] = p.indentedReply(
			request{method: r.method, path: r.path, body: r.body, edit: bearer(p.redeem(p.open(r.server)))},
			r.status,
		)
	}
	return files
}

type wireRequest struct {
	file, server, method, path, body string
	status                           int
}

func wireRequests(files map[string][]byte) []wireRequest {
	get, post := http.MethodGet, http.MethodPost
	apply, call := string(files["apply_request.json"]), string(files["call_request.json"])
	return []wireRequest{
		{file: "server.json", server: "linear", method: get, path: "/api/server", status: http.StatusOK},
		{file: "apply.json", server: "linear", method: post, path: "/api/apply", body: apply, status: http.StatusOK},
		{file: "call.json", server: "linear", method: post, path: "/api/call", body: call, status: http.StatusOK},
		{file: "server_minimal.json", server: "bare", method: get, path: "/api/server", status: http.StatusOK},
		{file: "error.json", server: "gone", method: get, path: "/api/server", status: http.StatusNotFound},
	}
}

func (p *page) indentedReply(r request, wantStatus int) []byte {
	p.t.Helper()
	status, body := p.do(r)
	var out bytes.Buffer
	if err := json.Indent(&out, bytes.TrimSpace(body), "", "  "); status != wantStatus || err != nil {
		p.t.Fatalf("%s %s = %d %s (%v), want %d", r.method, r.path, status, body, err, wantStatus)
	}
	return append(out.Bytes(), '\n')
}

func indented(t *testing.T, v any) []byte {
	t.Helper()
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return append(data, '\n')
}

func withoutBearer(t *testing.T, reply []byte) []byte {
	t.Helper()
	var session map[string]any
	if err := json.Unmarshal(reply, &session); err != nil || session["bearer"] == nil {
		t.Fatalf("session reply %s (%v), want a bearer", reply, err)
	}
	session["bearer"] = "bearer"
	return indented(t, session)
}

func missingKeys(reply map[string]any, v any) []string {
	var missing []string
	for _, key := range jsonKeys(reflect.TypeOf(v)) {
		if _, ok := reply[key]; !ok {
			missing = append(missing, key)
		}
	}
	return missing
}

func jsonKeys(typ reflect.Type) []string {
	var keys []string
	for field := range typ.Fields() {
		if field.Anonymous {
			keys = append(keys, jsonKeys(field.Type)...)
			continue
		}
		if name, _, _ := strings.Cut(field.Tag.Get("json"), ","); name != "" && name != "-" {
			keys = append(keys, name)
		}
	}
	return keys
}

// wireEnums parses backend.go, so a new constant reaches the page's check without being listed here.
func wireEnums(t *testing.T) []byte {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), "backend.go", nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	enums := map[string]any{
		"states": constValues(t, file, func(spec *ast.ValueSpec) bool { return typeName(spec) == "State" }),
		"command_problems": constValues(
			t,
			file,
			func(spec *ast.ValueSpec) bool { return typeName(spec) == "CommandProblem" },
		),
		"permissions": slices.Sorted(slices.Values(config.KnownPermissions)),
		"server_name": config.ValidServerName.String(),
	}
	return indented(t, enums)
}

func constValues(t *testing.T, file *ast.File, match func(*ast.ValueSpec) bool) []string {
	t.Helper()
	var values []string
	ast.Inspect(file, func(n ast.Node) bool {
		spec, ok := n.(*ast.ValueSpec)
		if !ok || !match(spec) {
			return true
		}
		for _, v := range spec.Values {
			values = append(values, stringConst(t, spec, v))
		}
		return true
	})
	slices.Sort(values)
	return values
}

func stringConst(t *testing.T, spec *ast.ValueSpec, v ast.Expr) string {
	t.Helper()
	if lit, ok := v.(*ast.BasicLit); ok && lit.Kind == token.STRING {
		if value, err := strconv.Unquote(lit.Value); err == nil {
			return value
		}
	}
	t.Fatalf("%s isn't a string constant", spec.Names[0].Name)
	return ""
}

func typeName(spec *ast.ValueSpec) string {
	ident, _ := spec.Type.(*ast.Ident)
	if ident == nil {
		return ""
	}
	return ident.Name
}
