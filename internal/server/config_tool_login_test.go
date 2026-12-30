//go:build test

package server_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/getfusi/mini/internal/auth"
	"github.com/getfusi/mini/internal/auth/authtest"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
	"github.com/getfusi/mini/internal/mcptest"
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

func TestLoginAction_removeServerWhileTheLoginFinishes_leavesNoTokenOrTools(t *testing.T) {
	for _, tc := range []struct {
		name    string
		arrange func(*testing.T, *heldStep) *oauthEnv
	}{
		{name: "removed during the token exchange", arrange: loginHeldAtTokenExchange},
		{name: "removed during the reconnect with the new token", arrange: loginHeldAtReconnect},
	} {
		t.Run(tc.name, func(t *testing.T) {
			step := newHeldStep(t)
			e := tc.arrange(t, step)
			callbackAnswered := deliverLoginCallback(t, startAuth(t, e.srv, "svc"))
			step.awaitReached("the login to reach the held step")

			assertRemoveOk(t, e.srv, "svc")
			step.release()
			testutil.WaitForReceive(t, callbackAnswered, "the login page to answer")
			e.srv.WaitForLogins()

			e.assertNoTokenOrTools()
			assertNoFile(t, "svc's server file", config.ServerPath(e.dir, "svc"))
		})
	}
}

func TestClose_duringTheReconnectOfAFinishedLogin_returnsAndLeavesNoTools(t *testing.T) {
	step := newHeldStep(t)
	e := loginHeldAtReconnect(t, step)
	authtest.CompleteAuthorization(t, startAuth(t, e.srv, "svc"), "test-code")
	step.awaitReached("the login's reconnect to reach initialize")

	closed := testutil.RunInBackground(func() error { e.srv.Close(); return nil })
	testutil.WaitForReceive(t, closed, "Close to return while the reconnect is held")

	if n := e.srv.ToolCount("svc"); n != 0 {
		t.Errorf("tools after Close = %d, want 0", n)
	}
}

func TestConfigAddServer_aCatalogServerIsKeptAndItsToolsAppearOnceTheUserLogsIn(t *testing.T) {
	e := newCatalogLoginEnv(t, func() {})
	e.srv.ListInCatalog(e.upstream.URL)

	added := e.addSvc()

	authURL, _ := added["url"].(string)
	if added["ok"] != true || added["needs_login"] != true || authURL == "" {
		t.Fatalf("add_server = %v, want it saved with a login URL", added)
	}
	if status, _ := e.call(
		map[string]any{"action": "status"},
	); !strings.Contains(
		status,
		`server \"svc\" needs a login`,
	) {
		t.Errorf("status = %s, want svc listed as needing a login", status)
	}
	if err := restartWithSavedServer(t, e.dir, "svc"); !errors.Is(err, transport.ErrReauthRequired) {
		t.Errorf("restart before the login = %v, want svc still waiting for one", err)
	}
	e.call(map[string]any{"action": "reload"}) // what the file watcher does, which must not end the login

	authtest.CompleteAuthorization(t, authURL, "test-code")
	e.srv.WaitForLogins()

	assertSvcServes(t, e.srv, "svc__ping")
	if err := restartWithSavedServer(t, e.dir, "svc"); err != nil {
		t.Errorf("restart after the login = %v, want svc connected", err)
	}
}

func TestConfigAddServer_aCatalogServerWhoseLoginCantStartStaysSaved(t *testing.T) {
	e := newCatalogLoginEnv(t, func() {})
	e.srv.ListInCatalog(e.upstream.URL)
	e.metadataDown.Store(true)

	added := e.addSvc()

	note, _ := added["note"].(string)
	if added["needs_login"] != true || added["url"] != nil || !strings.Contains(note, "config with action login") {
		t.Errorf("add_server = %v, want it to say the login didn't start and how to try again", added)
	}
	e.metadataDown.Store(false)
	authtest.CompleteAuthorization(t, startAuth(t, e.srv, "svc"), "test-code")
	e.srv.WaitForLogins()
	assertSvcServes(t, e.srv, "svc__ping")
}

func TestConfigAddServer_aServerOutsideTheCatalogThatWantsALoginIsRefused(t *testing.T) {
	e := newCatalogLoginEnv(t, func() {})
	e.srv.ListInCatalog("https://mcp.example.com/mcp")

	text, failed := e.addServer(map[string]any{"name": "svc", "url": e.upstream.URL + "/?api_key=synthetic-secret"})

	for _, want := range []string{
		"(401), so it wasn't added", "It may need a login", "Confirm the URL with the user",
		"mini add svc --url " + e.upstream.URL + "/",
	} {
		if !failed || !strings.Contains(text, want) {
			t.Errorf("add_server = %q (failed %v), want it refused saying %q", text, failed, want)
		}
	}
	if strings.Contains(text, "synthetic-secret") {
		t.Errorf("add_server = %q, want it without the URL's query", text)
	}
	e.assertNotSaved("svc")
	if config.IsOAuthDetected(e.dir, "svc") || e.metadataReads.Load() != 0 {
		t.Errorf("OAuth marker = %v, metadata reads = %d; want no login begun",
			config.IsOAuthDetected(e.dir, "svc"), e.metadataReads.Load())
	}
}

func TestConfigAddServer_removedWhileItsLoginIsOpen_leavesNothing(t *testing.T) {
	e := newCatalogLoginEnv(t, func() {})
	e.srv.ListInCatalog(e.upstream.URL)
	authURL, _ := e.addSvc()["url"].(string)

	assertRemoveOk(t, e.srv, "svc")
	authtest.CompleteAuthorization(t, authURL, "test-code")
	e.srv.WaitForLogins()

	e.assertSvcGone()
}

func TestConfigAddServer_removedWhileItsLoginStarts_leavesNoLogin(t *testing.T) {
	metadata := newHeldStep(t)
	e := newCatalogLoginEnv(t, metadata.hold)
	e.srv.ListInCatalog(e.upstream.URL)
	added := testutil.RunInBackground(func() error { e.addSvc(); return nil })
	metadata.awaitReached("the login to read the server's metadata")
	removeDone := make(chan struct{})
	go func() { defer close(removeDone); e.removeServer("svc") }()
	e.waitUntilQueuedOrDone("svc", removeDone)

	metadata.release()
	testutil.WaitForReceive(t, added, "add_server to return")
	testutil.WaitForReceive(t, removeDone, "remove_server to return")
	e.srv.WaitForLogins() // a login left open would wait here for its browser

	e.assertSvcGone()
}

// catalogLoginEnv has an upstream that wants a browser login, which a test can list in the catalog.
type catalogLoginEnv struct {
	configToolEnv
	upstream      *mcptest.Server
	metadataDown  atomic.Bool
	metadataReads atomic.Int32
}

func newCatalogLoginEnv(t *testing.T, beforeMetadata func()) *catalogLoginEnv {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.DangerousAllowPrivateURLs = true
	cfg.DisableLoginBrowserOpen = true
	e := &catalogLoginEnv{configToolEnv: newConfigToolEnvWithConfig(t, cfg)}
	tokens := authtest.NewTokenServer(t)
	e.upstream = mcptest.NewHTTP(t, mcptest.Upstream{
		Tools: pingTools,
		Authorize: func(r mcptest.Request) bool {
			return r.Header.Get("Authorization") == "Bearer "+tokens.AccessToken
		},
		Intercept: func(w http.ResponseWriter, r *http.Request) bool {
			if !strings.HasPrefix(r.URL.Path, "/.well-known/") {
				return false
			}
			e.metadataReads.Add(1)
			beforeMetadata()
			e.serveMetadata(w, r, tokens.TokenURL())
			return true
		},
	})
	return e
}

func (e *catalogLoginEnv) serveMetadata(w http.ResponseWriter, r *http.Request, tokenURL string) {
	if e.metadataDown.Load() || r.URL.Path != "/.well-known/oauth-authorization-server" {
		http.NotFound(w, r)
		return
	}
	issuer := "http://" + r.Host
	testutil.WriteJSON(w, http.StatusOK, map[string]any{
		"issuer": issuer, "authorization_endpoint": issuer + "/authorize", "token_endpoint": tokenURL,
		"code_challenge_methods_supported": []string{"S256"}, "client_id_metadata_document_supported": true,
	})
}

func (e *catalogLoginEnv) addSvc() map[string]any {
	e.t.Helper()
	text, failed := e.addServer(map[string]any{"name": "svc", "transport": "http", "url": e.upstream.URL})
	if failed {
		e.t.Errorf("add_server failed: %s", text)
	}
	return parseEnvelope(e.t, text)
}

func (e *catalogLoginEnv) assertSvcGone() {
	e.t.Helper()
	e.assertNotSaved("svc")
	assertNoFile(e.t, "svc's token", auth.TokenPath(e.dir, "svc"))
	assertSvcServes(e.t, e.srv)
}

func deliverLoginCallback(t *testing.T, authURL string) <-chan error {
	callback := authtest.CallbackURL(t, authURL, "test-code")
	// the login page answers only after the token exchange, which these tests hold
	return testutil.RunInBackground(func() error {
		authtest.DeliverCallback(callback)
		return nil
	})
}

func loginHeldAtTokenExchange(t *testing.T, step *heldStep) *oauthEnv {
	e := newOAuthEnv(t, func(loginToken string) *mcptest.Server {
		return fakeOAuthMCPServer(t, loginToken, pingTools)
	})
	holdNextTokenRequest(t, e.tokens, step)
	return e
}

func loginHeldAtReconnect(t *testing.T, step *heldStep) *oauthEnv {
	return newOAuthEnv(t, func(loginToken string) *mcptest.Server {
		return mcptest.NewHTTP(t, mcptest.Upstream{
			Tools:     pingTools,
			Intercept: serveOAuthMetadata,
			Authorize: func(r mcptest.Request) bool {
				authorized := r.Header.Get("Authorization") == "Bearer "+loginToken
				if authorized && r.Method == "initialize" {
					step.hold()
				}
				return authorized
			},
		})
	})
}

func holdNextTokenRequest(t *testing.T, tokens *authtest.TokenServer, step *heldStep) {
	// The token server closes ready itself, so it can't be step.reached, which only step.arrive closes.
	ready := make(chan struct{})
	tokens.Mu.Lock()
	tokens.HoldReady, tokens.HoldGate = ready, step.gate
	tokens.Mu.Unlock()
	go func() {
		select {
		case <-ready:
			step.arrive()
		case <-t.Context().Done():
		}
	}()
	t.Cleanup(step.release) // the token server waits on the gate alone, and closes before earlier cleanups
}
