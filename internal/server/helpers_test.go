//go:build test

package server_test

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/getfusi/mini/internal/auth"
	"github.com/getfusi/mini/internal/auth/authtest"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/mcptest"
	"github.com/getfusi/mini/internal/server"
	"github.com/getfusi/mini/internal/testutil"
	"github.com/getfusi/mini/internal/transport"
)

func rawServe(t *testing.T, srv *server.Server, input []byte) [][]byte {
	t.Helper()
	ctx := context.Background()
	var out bytes.Buffer
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, bytes.NewReader(input), &out) }()
	<-done
	var lines [][]byte
	for _, line := range bytes.Split(bytes.TrimSpace(out.Bytes()), []byte("\n")) {
		if len(bytes.TrimSpace(line)) > 0 {
			lines = append(lines, line)
		}
	}
	return lines
}

func toolsList(t *testing.T, srv *server.Server) []map[string]any {
	t.Helper()
	msgs := serveAll(t, srv, rpc("tools/list", nil))
	for _, m := range msgs {
		if res, ok := m["result"].(map[string]any); ok {
			if tools, ok := res["tools"].([]any); ok {
				out := make([]map[string]any, len(tools))
				for i, tool := range tools {
					out[i] = tool.(map[string]any)
				}
				return out
			}
		}
	}
	t.Fatal("no tools/list result found")
	return nil
}

func parseRPCResponse(t *testing.T, data []byte) map[string]any {
	t.Helper()
	var resp map[string]any
	if err := json.Unmarshal(data, &resp); err != nil {
		t.Fatalf("parse RPC response: %v\nraw: %s", err, data)
	}
	return resp
}

func toolNames(tools []map[string]any) []string {
	names := make([]string, len(tools))
	for i, t := range tools {
		names[i] = t["name"].(string)
	}
	return names
}

func addEdgeConn(params addConnectionParams) {
	params.T.Helper()
	writeTestServerConfig(params.T, params.Server, params.Config)
	if err := params.Server.AddConnection(
		context.Background(),
		withFakeCommand(params.Config),
		params.Connection,
	); err != nil {
		params.T.Fatalf("AddConnection %s: %v", params.Config.Name, err)
	}
}

func containsName(tools []map[string]any, name string) bool {
	for _, t := range tools {
		if t["name"] == name {
			return true
		}
	}
	return false
}

func assertRemoveOk(t *testing.T, srv *server.Server, serverName string) {
	t.Helper()
	removing := inBackground(srv, newTestSession(t, removeServerCall(serverName)))
	output := testutil.WaitForReceive(t, removing.output, "remove_server to return")
	assertConfigOk(t, removing.session.response(t, output))
}

func removeServerCall(serverName string) []byte {
	return callTool("config", map[string]any{"action": "remove_server", "server": serverName})
}

func assertConfigOk(t *testing.T, resp map[string]any) {
	t.Helper()
	text := toolResultText(t, resp)
	var result map[string]any
	if err := json.Unmarshal([]byte(text), &result); err != nil {
		t.Fatalf("expected JSON result: %s", text)
	}
	if result["error"] != nil {
		t.Errorf("expected ok=true, got: %v", result)
	}
}

type addConnectionParams struct {
	T          *testing.T
	Server     *server.Server
	Config     config.ServerConfig
	Connection *transport.FakeConnection
}

func assertIsErrorResult(t *testing.T, resp map[string]any) {
	t.Helper()
	result := resp["result"].(map[string]any)
	if result["isError"] != true {
		t.Errorf("expected isError=true, got: %v", result)
	}
}

func findTool(tools []map[string]any, name string) map[string]any {
	for _, t := range tools {
		if t["name"] == name {
			return t
		}
	}
	return nil
}

func fakeConnWithError(name string) *transport.FakeConnection {
	return &transport.FakeConnection{
		Tools: []transport.ToolDefinition{
			{Name: name, Description: name, InputSchema: json.RawMessage(`{}`)},
		},
		Responses: map[string]json.RawMessage{
			"tools/call": json.RawMessage(`{"content":[{"type":"text","text":"ok"}],"isError":true}`),
		},
	}
}

func assertProjectedFields(params assertProjectedFieldsParams) {
	params.T.Helper()
	data := parseProxyEnvelope(params.T, params.Text).Data
	for _, key := range params.Present {
		if data[key] == nil {
			params.T.Errorf("field %q missing from projected data %v", key, data)
		}
	}
	for _, key := range params.Absent {
		if data[key] != nil {
			params.T.Errorf("field %q survived projection in %v", key, data)
		}
	}
}

type assertProjectedFieldsParams struct {
	T       *testing.T
	Text    string
	Present []string
	Absent  []string
}

type heldStep struct {
	t       *testing.T
	reached chan struct{}
	gate    chan struct{}
	arrive  func()
	release func()
}

func newHeldStep(t *testing.T) *heldStep {
	h := &heldStep{t: t, reached: make(chan struct{}), gate: make(chan struct{})}
	h.arrive = sync.OnceFunc(func() { close(h.reached) })
	h.release = sync.OnceFunc(func() { close(h.gate) })
	t.Cleanup(h.release)
	return h
}

func (h *heldStep) hold() {
	h.arrive()
	select {
	case <-h.gate:
	case <-h.t.Context().Done(): // a failing test must not hang in a server's Close on a held handler
	}
}

func (h *heldStep) awaitReached(what string) {
	h.t.Helper()
	testutil.WaitForReceive(h.t, h.reached, what)
}

func assertNoFile(t *testing.T, what, path string) {
	t.Helper()
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%s: stat = %v, want no file", what, err)
	}
}

var svcLifecycleChanges = []struct {
	name        string
	change      func(*testing.T, *server.Server)
	servesAfter []string
}{
	{
		name:   "removed",
		change: func(t *testing.T, srv *server.Server) { assertRemoveOk(t, srv, "svc") },
	},
	{
		name: "replaced",
		change: func(t *testing.T, srv *server.Server) {
			if err := srv.AddConnection(
				context.Background(),
				config.ServerConfig{Name: "svc"},
				fakeConn("replacement"),
			); err != nil {
				t.Fatal(err)
			}
		},
		servesAfter: []string{"svc__replacement"},
	},
}

func assertSvcServes(t *testing.T, srv *server.Server, want ...string) {
	t.Helper()
	var got []string
	for _, name := range toolNames(toolsList(t, srv)) {
		if strings.HasPrefix(name, "svc__") {
			got = append(got, name)
		}
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("svc serves %v, want %v", got, want)
	}
}

var nonASCIIHosts = []struct{ host, wantLookup string }{
	{host: "b\u00fccher.example", wantLookup: "xn--bcher-kva.example"},
	{host: "mcp.l\u0130near.app", wantLookup: "mcp.xn--linear-qyd.app"},
}

func atHost(loopbackURL, host string) string {
	return strings.Replace(loopbackURL, "127.0.0.1", host, 1)
}

type loginUpstream struct {
	*mcptest.Server
	metadataDown  atomic.Bool
	loginEndpoint string // replaces the login page and token endpoint the metadata names
	tokens        *authtest.TokenServer
}

func newLoginUpstream(t *testing.T, beforeMetadata func()) *loginUpstream {
	t.Helper()
	tokens := authtest.NewTokenServer(t)
	u := &loginUpstream{tokens: tokens}
	u.Server = mcptest.NewHTTP(t, mcptest.Upstream{
		Tools: pingTools,
		Authorize: func(r mcptest.Request) bool {
			return r.Header.Get("Authorization") == "Bearer "+tokens.AccessToken
		},
		Intercept: func(w http.ResponseWriter, r *http.Request) bool {
			if !strings.HasPrefix(r.URL.Path, "/.well-known/") {
				return false
			}
			beforeMetadata()
			u.serveMetadata(w, r, tokens.TokenURL())
			return true
		},
	})
	return u
}

func (u *loginUpstream) serveMetadata(w http.ResponseWriter, r *http.Request, tokenURL string) {
	if r.URL.Path == "/.well-known/register" {
		testutil.WriteJSON(w, http.StatusCreated, map[string]any{"client_id": "registered"})
		return
	}
	if u.metadataDown.Load() || r.URL.Path != "/.well-known/oauth-authorization-server" {
		http.NotFound(w, r)
		return
	}
	issuer := "http://" + r.Host
	authorizeURL := cmp.Or(u.loginEndpoint, issuer+"/authorize")
	testutil.WriteJSON(w, http.StatusOK, map[string]any{
		"issuer": issuer, "authorization_endpoint": authorizeURL, "token_endpoint": cmp.Or(u.loginEndpoint, tokenURL),
		"code_challenge_methods_supported": []string{"S256"}, "registration_endpoint": issuer + "/.well-known/register",
	})
}

// allowLoopbackLoginEndpoints lets an agent-added server's login run on the test's own servers.
func allowLoopbackLoginEndpoints(t *testing.T) {
	t.Helper()
	auth.UseLoopbackEndpoints()
	t.Cleanup(auth.ResetEndpointValidation)
}

func useOneCallbackPort(t *testing.T) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	listener.Close()
	t.Cleanup(auth.UseDefaultCallbackPort(listener.Addr().(*net.TCPAddr).Port))
}

type catalogLoginEnv struct{ configToolEnv }

func newCatalogLoginEnv(t *testing.T, catalog ...*loginUpstream) *catalogLoginEnv {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.DangerousAllowPrivateURLs = true
	cfg.BrowserCommand = "true"
	e := &catalogLoginEnv{newConfigToolEnvWithConfig(t, cfg)}
	for _, upstream := range catalog {
		e.srv.ListInCatalog(upstream.URL, upstream.URL)
	}
	return e
}

func (e *catalogLoginEnv) add(name string, upstream *loginUpstream) map[string]any {
	e.t.Helper()
	text, failed := e.addServer(map[string]any{"name": name, "transport": "http", "url": upstream.URL})
	if failed {
		e.t.Errorf("add_server failed: %s", text)
	}
	return parseEnvelope(e.t, text)
}

func (e *catalogLoginEnv) login(name string) map[string]any {
	e.t.Helper()
	text, _ := e.call(map[string]any{"action": "login", "server": name})
	return parseEnvelope(e.t, text)
}

// takeBrowserLaunches reports whether mini opened the browser since the last call. It writes the page the browser
// opens before it answers.
func (e *catalogLoginEnv) takeBrowserLaunches() bool {
	e.t.Helper()
	pages, err := filepath.Glob(filepath.Join(auth.LaunchDir(e.dir), "*.html"))
	if err != nil {
		e.t.Fatal(err)
	}
	for _, page := range pages {
		if err := os.Remove(page); err != nil {
			e.t.Fatal(err)
		}
	}
	return len(pages) > 0
}

// newEnvWithAnApprovedLogin holds svc's login at its token exchange until finish; other needs a login on the same port.
func newEnvWithAnApprovedLogin(t *testing.T) (e *catalogLoginEnv, finish func()) {
	t.Helper()
	useOneCallbackPort(t)
	step := newHeldStep(t)
	first, second := newLoginUpstream(t, func() {}), newLoginUpstream(t, func() {})
	e = newCatalogLoginEnv(t, first, second)
	authURL, _ := e.add("svc", first)["url"].(string)
	e.add("other", second)
	holdNextTokenRequest(t, first.tokens, step)
	callbackAnswered := deliverLoginCallback(t, authURL)
	step.awaitReached("the token exchange")
	return e, func() {
		step.release()
		testutil.WaitForReceive(t, callbackAnswered, "the login page to answer")
		e.srv.WaitForLogins()
	}
}
