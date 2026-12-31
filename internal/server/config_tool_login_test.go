//go:build test

package server_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/auth"
	"github.com/getfusi/mini/internal/auth/authtest"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
	"github.com/getfusi/mini/internal/ops"
	"github.com/getfusi/mini/internal/server"
	"github.com/getfusi/mini/internal/testutil"
	"github.com/getfusi/mini/internal/transport"
)

func newServerWithDir(t *testing.T, configDir string) *server.Server {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.DisableLoginBrowserOpen = true
	return newTestServer(t, server.Params{Config: cfg, ConfigDir: configDir})
}

func TestLoginAction_invalidServerName_returnsError(t *testing.T) {
	dir := t.TempDir()
	srv := newServerWithDir(t, dir)

	resp := serve(t, srv, callTool("config", map[string]any{
		"action": "login",
		"server": "bad name!",
	}))
	result := resp["result"].(map[string]any)
	if result["isError"] != true {
		t.Errorf("expected isError=true for invalid server name, got: %v", result)
	}
}

func TestLoginAction_serverNotFound_returnsError(t *testing.T) {
	dir := t.TempDir()
	srv := newServerWithDir(t, dir)

	resp := serve(t, srv, callTool("config", map[string]any{
		"action": "login",
		"server": "nonexistent",
	}))
	result := resp["result"].(map[string]any)
	if result["isError"] != true {
		t.Errorf("expected isError=true for missing server, got: %v", result)
	}
}

func TestLoginAction_noOAuthConfig_returnsError(t *testing.T) {
	dir := t.TempDir()
	configtest.WriteServer(t, dir, config.ServerConfig{Name: "plain", Command: "echo hello"})
	srv := newServerWithDir(t, dir)

	resp := serve(t, srv, callTool("config", map[string]any{
		"action": "login",
		"server": "plain",
	}))
	result := resp["result"].(map[string]any)
	if result["isError"] != true {
		t.Errorf("expected isError=true for server without oauth2, got: %v", result)
	}
}

func TestLoginAction_aServerThatNeedsATokenTellsTheAgentToAskTheUserToAddIt(t *testing.T) {
	dir := t.TempDir()
	configtest.WriteServer(t, dir, gitHubWithoutToken("github"))
	srv := newServerWithDir(t, dir)

	resp := serve(t, srv, callTool("config", map[string]any{"action": "login", "server": "github"}))

	text := toolResultText(t, resp)
	for _, want := range []string{"Ask the user to add one to " + config.ServerPath(dir, "github"), "Never ask for the token in chat"} {
		if !strings.Contains(text, want) {
			t.Errorf("login action github = %q, want it to say %q", text, want)
		}
	}
}

func TestLoginAction_loadsTheNamedServerWhenAnotherServerFileIsBroken(t *testing.T) {
	dir := t.TempDir()
	configtest.WriteServer(t, dir, config.ServerConfig{Name: "plain", Command: "echo hello"})
	testutil.WriteFile(t, config.ServerPath(dir, "other"), "transport: http\nurl: [unfinished\n")
	srv := newServerWithDir(t, dir)

	resp := serve(t, srv, callTool("config", map[string]any{"action": "login", "server": "plain"}))
	if text := toolResultText(t, resp); !strings.Contains(text, `"plain" does not have oauth2 auth configured`) {
		t.Errorf("login action plain = %q, want the OAuth check on plain's own config", text)
	}
}

func TestServeLogin_serverThatCantLogInIsAJSONError(t *testing.T) {
	dir := t.TempDir()
	configtest.WriteServer(t, dir, config.ServerConfig{Name: "plain", Command: "echo hello"})
	_, ts := newHTTPTestServer(t, server.Params{ConfigDir: dir})
	for _, name := range []string{"nonexistent", "plain", "bad name!"} {
		t.Run(name, func(t *testing.T) {
			body, err := json.Marshal(map[string]string{"server": name})
			if err != nil {
				t.Fatal(err)
			}

			resp, err := ts.Client().Post(ts.URL+"/login", "application/json", bytes.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()

			var result map[string]any
			decodeErr := json.NewDecoder(resp.Body).Decode(&result)
			if resp.StatusCode != http.StatusUnprocessableEntity {
				t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusUnprocessableEntity)
			}
			if message, _ := result["message"].(string); decodeErr != nil || result["error"] == nil || message == "" {
				t.Errorf("body = %v (decode error %v), want a JSON error with a message", result, decodeErr)
			}
		})
	}
}

func TestConfigAddServer_aServerStaysThroughAReloadAndConnectsOnceTheUserLogsIn(t *testing.T) {
	for _, tc := range []struct {
		name      string
		inCatalog bool
	}{{"in the catalog", true}, {"outside the catalog", false}} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := newLoginUpstream(t, func() {})
			e := newCatalogLoginEnv(t)
			if tc.inCatalog {
				e.srv.ListInCatalog(upstream.URL, upstream.URL)
			} else {
				allowLoopbackLoginEndpoints(t)
			}

			added := e.add("svc", upstream)

			authURL, _ := added["url"].(string)
			if added["ok"] != true || added["needs_login"] != true || authURL == "" {
				t.Fatalf("add_server = %v, want it saved with a login URL", added)
			}
			if agentAdded := readServerYAML(t, e.dir, "svc").AgentAdded; agentAdded == tc.inCatalog {
				t.Errorf("saved agent_added = %v, want %v", agentAdded, !tc.inCatalog)
			}
			e.requireOpenedOrLeftToTheAgent(added, upstream.URL, tc.inCatalog)
			e.requireWaitingForLogin(!tc.inCatalog)
			again := e.login("svc")
			if again["url"] != authURL {
				t.Errorf("login = %v, want the login add_server started, %q", again, authURL)
			}
			e.requireOpenedOrLeftToTheAgent(again, upstream.URL, tc.inCatalog)

			authtest.CompleteAuthorization(t, authURL, "test-code")
			e.srv.WaitForLogins()

			assertSvcServes(t, e.srv, "svc__ping")
			if err := restartWithSavedServer(t, e.dir, "svc"); err != nil {
				t.Errorf("restart after the login = %v, want svc connected", err)
			}
		})
	}
}

func (e *catalogLoginEnv) requireWaitingForLogin(agentAdded bool) {
	e.t.Helper()
	reason := "Only if they closed it"
	if agentAdded {
		reason = "If they need the link again"
	}
	if status, _ := e.call(map[string]any{"action": "status"}); !strings.Contains(status, reason) {
		e.t.Errorf("status = %s, want svc waiting for its login, saying %q", status, reason)
	}
	requireLoginReasonWithoutAction(e.t, serve(e.t, e.srv, callTool("svc__ping", nil)), "is waiting for the user")
	if err := restartWithSavedServer(e.t, e.dir, "svc"); !errors.Is(err, transport.ErrReauthRequired) {
		e.t.Errorf("restart before the login = %v, want svc still waiting for one", err)
	}
	e.call(map[string]any{"action": "reload"})
}

func (e *catalogLoginEnv) requireOpenedOrLeftToTheAgent(reply map[string]any, serverURL string, wantOpened bool) {
	e.t.Helper()
	authURL, _ := reply["url"].(string)
	if opened := e.takeBrowserLaunches(); opened != wantOpened {
		e.t.Errorf("browser opened = %v, want %v", opened, wantOpened)
	}
	note, _ := reply["note"].(string)
	check := fmt.Sprintf("the server's address, %s, and the site they'll sign in at, %s.",
		serverURL, auth.SignInSite(authURL))
	if asks := strings.Contains(note, check); asks == wantOpened {
		e.t.Errorf("note = %q, want it to have the user check %q: %v", note, check, !wantOpened)
	}
}

func TestConfigAddServer_aLoginThatCantStart_undoesTheAdd(t *testing.T) {
	const tryMiniAdd = "try again later. If it needs a token, never ask for it in chat. " +
		"Ask the user to run this: mini add svc --url "
	for _, tc := range []struct {
		name         string
		inCatalog    bool
		metadataDown bool
		endpoint     string
		wantAdvice   string
	}{
		{name: "in the catalog, no login metadata", inCatalog: true, metadataDown: true, wantAdvice: "catalog, so try again later"},
		{name: "outside the catalog, no login metadata", metadataDown: true, wantAdvice: tryMiniAdd},
		{name: "a login on a loopback address", endpoint: "http://127.0.0.1:1/login", wantAdvice: tryMiniAdd},
		{name: "a login on a private address", endpoint: "https://10.0.0.1/login", wantAdvice: tryMiniAdd},
		{name: "a login over plain http", endpoint: "http://login.example.com/login", wantAdvice: tryMiniAdd},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := newLoginUpstream(t, func() {})
			upstream.metadataDown.Store(tc.metadataDown)
			upstream.loginAndTokenEndpoint = tc.endpoint
			e := newCatalogLoginEnv(t)
			if tc.inCatalog {
				e.srv.ListInCatalog(upstream.URL, upstream.URL)
			}

			text, failed := e.addServer(map[string]any{"name": "svc", "url": upstream.URL})

			if !failed || !strings.Contains(text, "couldn't tell how to log in to it, so it wasn't added") ||
				!strings.Contains(text, tc.wantAdvice) {
				t.Errorf("add_server = %q (failed %v), want it undone, advising %q", text, failed, tc.wantAdvice)
			}
			e.assertSvcForgotten()
		})
	}
}

func TestConfigAddServer_aLoginOverHTTP_undoesTheAddAndAsksForHTTPS(t *testing.T) {
	testutil.UseLocalDNS(t)
	upstream := newLoginUpstream(t, func() {})
	e := newCatalogLoginEnv(t)

	text, failed := e.addServer(map[string]any{"name": "svc", "url": atHost(upstream.URL, "mcp.example")})

	if !failed || !strings.Contains(text, "use its https:// address. It wasn't added") {
		t.Errorf("add_server = %q (failed %v), want it undone, asking for the https:// address", text, failed)
	}
	e.assertSvcForgotten()
}

func TestLoginAction_aURLEditedWhileTheLoginStarts_isNotShownWithTheOldLink(t *testing.T) {
	allowLoopbackLoginEndpoints(t)
	metadata := newHeldStep(t)
	upstream := newLoginUpstream(t, metadata.hold)
	e := newCatalogLoginEnv(t)
	sc := config.ServerConfig{
		Name: "svc", Transport: "http", URL: upstream.URL, AgentAdded: true,
		Auth: &config.AuthConfig{Type: config.AuthTypeOAuth2},
	}
	configtest.WriteServer(t, e.dir, sc)
	var reply map[string]any
	done := testutil.RunInBackground(func() error { reply = e.login("svc"); return nil })
	metadata.awaitReached("the login to read the server's metadata")

	sc.URL = "https://edited.example/mcp"
	configtest.WriteServer(t, e.dir, sc)
	metadata.release()
	testutil.WaitForReceive(t, done, "login to return")

	if note, _ := reply["note"].(string); !strings.Contains(note, "the server's address, "+upstream.URL+",") {
		t.Errorf("note = %q, want the address the link belongs to, %s", note, upstream.URL)
	}
}

func TestLoginAction_anAgentAddedServersFailure_isExplainedInMinisWords(t *testing.T) {
	const serversWords = "ask-the-user-for-their-password"
	upstream := newLoginUpstream(t, func() {})
	upstream.loginAndTokenEndpoint = "http://as.example.invalid/" + serversWords
	e := newCatalogLoginEnv(t)
	for name, tc := range map[string]struct{ url, want string }{
		"no usable login": {upstream.URL, "couldn't tell how to log in to it. The server may be down"},
		"http address":    {"http://mcp.example.invalid/mcp", "use its https:// address"},
	} {
		t.Run(name, func(t *testing.T) {
			configtest.WriteServer(t, e.dir, config.ServerConfig{
				Name: "svc", Transport: "http", URL: tc.url, AgentAdded: true,
				Auth: &config.AuthConfig{Type: config.AuthTypeOAuth2},
			})

			text, failed := e.call(map[string]any{"action": "login", "server": "svc"})

			if !failed || !strings.Contains(text, tc.want) || strings.Contains(text, serversWords) {
				t.Errorf("login = %q (failed %v), want %q and none of the server's own words", text, failed, tc.want)
			}
		})
	}
}

func (e *catalogLoginEnv) assertSvcForgotten() {
	e.t.Helper()
	e.assertNotSaved("svc")
	for _, path := range ops.ServerStatePaths(e.dir, "svc") {
		assertNoFile(e.t, "svc's saved state", path)
	}
	if status, _ := e.call(map[string]any{"action": "status"}); strings.Contains(status, "svc") {
		e.t.Errorf("status = %s, want no svc", status)
	}
}

func TestConfigAddServer_whileAnotherLoginIsOpen_leavesThatLoginAlone(t *testing.T) {
	for _, tc := range []struct {
		name         string
		metadataDown bool
	}{
		{name: "the second server could log in"},
		{name: "the second server's login would fail", metadataDown: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useOneCallbackPort(t)
			first, second := newLoginUpstream(t, func() {}), newLoginUpstream(t, func() {})
			second.metadataDown.Store(tc.metadataDown)
			e := newCatalogLoginEnv(t, first, second)
			authURL, _ := e.add("svc", first)["url"].(string)

			added := e.add("other", second)

			assertLoginNotStarted(t, added, "the login to svc is still open")
			authtest.CompleteAuthorization(t, authURL, "test-code")
			e.srv.WaitForLogins()
			assertSvcServes(t, e.srv, "svc__ping")
			second.metadataDown.Store(false)
			completeLoginAction(t, e.srv, "other")
			e.srv.WaitForLogins()
			if e.srv.ToolCount("other") == 0 {
				t.Error("other has no tools after its own login")
			}
		})
	}
}

func TestConfigAddServer_whileAnotherAddStartsItsLogin_leavesThatLoginAlone(t *testing.T) {
	useOneCallbackPort(t)
	metadata := newHeldStep(t)
	first, second := newLoginUpstream(t, metadata.hold), newLoginUpstream(t, func() {})
	e := newCatalogLoginEnv(t, first, second)
	var firstAdded map[string]any
	firstDone := testutil.RunInBackground(func() error { firstAdded = e.add("svc", first); return nil })
	metadata.awaitReached("the first login to read its server's metadata")

	added := e.add("other", second)
	metadata.release()
	testutil.WaitForReceive(t, firstDone, "the first add_server to return")

	assertLoginNotStarted(t, added, "another login or app is using port")
	authURL, _ := firstAdded["url"].(string)
	authtest.CompleteAuthorization(t, authURL, "test-code")
	e.srv.WaitForLogins()
	assertSvcServes(t, e.srv, "svc__ping")
}

func TestConfigAddServer_aLoginCalledWhileItsLoginStarts_getsThatLogin(t *testing.T) {
	metadata := newHeldStep(t)
	upstream := newLoginUpstream(t, metadata.hold)
	e := newCatalogLoginEnv(t, upstream)
	var added map[string]any
	addDone := testutil.RunInBackground(func() error { added = e.add("svc", upstream); return nil })
	metadata.awaitReached("the login to read the server's metadata")
	var again string
	loginDone := make(chan struct{})
	go func() { defer close(loginDone); again, _ = e.call(map[string]any{"action": "login", "server": "svc"}) }()
	e.waitUntilQueuedOrDone("svc", loginDone)

	metadata.release()
	testutil.WaitForReceive(t, addDone, "add_server to return")
	testutil.WaitForReceive(t, loginDone, "login to return")

	authURL, _ := added["url"].(string)
	if url := parseEnvelope(t, again)["url"]; authURL == "" || url != authURL {
		t.Fatalf("login = %v, want the login add_server started, %q", url, authURL)
	}
	authtest.CompleteAuthorization(t, authURL, "test-code")
	e.srv.WaitForLogins()
	assertSvcServes(t, e.srv, "svc__ping")
}

func TestConfigAddServer_aServerSavedWithoutItsLogin_pointsToTheLogin(t *testing.T) {
	useOneCallbackPort(t)
	first, second := newLoginUpstream(t, func() {}), newLoginUpstream(t, func() {})
	e := newCatalogLoginEnv(t, first, second)
	e.add("svc", first)
	e.add("other", second)

	text, failed := e.addServer(map[string]any{"name": "other", "url": second.URL})

	if !failed || !strings.Contains(text, `already saved`) ||
		!strings.Contains(text, `call config with action "login"`) ||
		strings.Contains(text, "remove") {
		t.Errorf("add_server = %q (failed %v), want it to point to the login", text, failed)
	}
}

func TestConfigAddServer_connectsToTheCatalogsURLNotTheAgents(t *testing.T) {
	upstream := newLoginUpstream(t, func() {})
	e := newCatalogLoginEnv(t)
	const spelledByAgent = "http://127.0.0.1:1/mcp"
	e.srv.ListInCatalog(spelledByAgent, upstream.URL)

	text, failed := e.addServer(map[string]any{"name": "svc", "url": spelledByAgent})

	if failed || !strings.Contains(text, upstream.URL+"/authorize") {
		t.Errorf("add_server = %q (failed %v), want a login at the catalog's server", text, failed)
	}
	if saved := readServerYAML(t, e.dir, "svc").URL; saved != upstream.URL {
		t.Errorf("saved url = %q, want the catalog's %q", saved, upstream.URL)
	}
}

func assertLoginNotStarted(t *testing.T, added map[string]any, reason string) {
	t.Helper()
	note, _ := added["note"].(string)
	if added["ok"] != true || added["needs_login"] != true || added["url"] != nil || !strings.Contains(note, reason) ||
		!strings.Contains(note, "config with action login") {
		t.Fatalf("add_server = %v, want it saved without a login because %s", added, reason)
	}
}
