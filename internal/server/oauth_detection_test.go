//go:build test

package server_test

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/getfusi/mini/internal/auth"
	"github.com/getfusi/mini/internal/auth/authtest"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
	"github.com/getfusi/mini/internal/mcptest"
	"github.com/getfusi/mini/internal/testutil"
)

func TestAddUpstream_detectsOAuthFrom401(t *testing.T) {
	mcpSrv := testutil.Serve(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("WWW-Authenticate", "Bearer")
		w.WriteHeader(http.StatusUnauthorized)
	})

	dir := t.TempDir()
	configtest.WriteServer(t, dir, config.ServerConfig{Name: "needsauth", Transport: "http", URL: mcpSrv.URL})
	srv := newServerWithDir(t, dir)
	defer srv.Close()

	sc := loadServerConfig(t, dir, "needsauth")
	err := srv.AddUpstream(context.Background(), sc)
	testutil.ErrorContains(t, err, "mini login needsauth")

	if !config.IsOAuthDetected(dir, "needsauth") {
		t.Error("expected the oauth-detected marker to be written")
	}
	got := loadServerConfig(t, dir, "needsauth")
	if got.Auth == nil || got.Auth.Type != "oauth2" {
		t.Errorf("Auth = %+v, want type oauth2 merged in from the detected marker", got.Auth)
	}
}

func TestAddUpstream_doesNotOverwriteExistingAuth(t *testing.T) {
	mcpSrv := testutil.Serve(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("WWW-Authenticate", "Bearer")
		w.WriteHeader(http.StatusUnauthorized)
	})

	dir := t.TempDir()
	configtest.WriteServer(t, dir, config.ServerConfig{
		Name:      "hasauth",
		Transport: "http",
		URL:       mcpSrv.URL,
		Auth: &config.AuthConfig{
			Type:  "apikey",
			Token: "secret",
		},
	})
	srv := newServerWithDir(t, dir)
	defer srv.Close()

	sc := loadServerConfig(t, dir, "hasauth")
	if err := srv.AddUpstream(context.Background(), sc); err == nil {
		t.Fatal("expected AddUpstream to return an error")
	}

	got := readServerYAML(t, dir, "hasauth")
	if got.Auth == nil || got.Auth.Type != "apikey" {
		t.Errorf("Auth = %+v, existing apikey config was clobbered", got.Auth)
	}
}

func TestAddUpstream_bare401WithNoEvidenceDoesNotMarkOAuth(t *testing.T) {
	mcpSrv := testutil.Serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/.well-known/oauth-protected-resource" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	})

	dir := t.TempDir()
	configtest.WriteServer(t, dir, config.ServerConfig{Name: "plain401", Transport: "http", URL: mcpSrv.URL})
	srv := newServerWithDir(t, dir)
	defer srv.Close()

	sc := loadServerConfig(t, dir, "plain401")
	err := srv.AddUpstream(context.Background(), sc)
	if err == nil {
		t.Fatal("expected AddUpstream to return an error")
	}
	if strings.Contains(err.Error(), "needs a login") {
		t.Errorf("error should not claim OAuth is required, got: %v", err)
	}

	if config.IsOAuthDetected(dir, "plain401") {
		t.Error("a bare 401 with no PRM/header evidence must not write the oauth-detected marker")
	}
}

func TestAddUpstream_staticBearerHeaderIsNotMisclassifiedAsOAuth(t *testing.T) {
	mcpSrv := testutil.Serve(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("WWW-Authenticate", "Bearer")
		w.WriteHeader(http.StatusUnauthorized)
	})

	dir := t.TempDir()
	configtest.WriteServer(t, dir, config.ServerConfig{
		Name:      "statictoken",
		Transport: "http",
		URL:       mcpSrv.URL,
		Headers:   map[string]string{"Authorization": "Bearer some-static-token"},
	})
	srv := newServerWithDir(t, dir)
	defer srv.Close()

	sc := loadServerConfig(t, dir, "statictoken")
	if err := srv.AddUpstream(context.Background(), sc); err == nil {
		t.Fatal("expected AddUpstream to return an error")
	}

	if config.IsOAuthDetected(dir, "statictoken") {
		t.Error(
			"a server with a manually-configured Authorization header must never be marked oauth2 — RFC 6750 mandates the same Bearer challenge for an expired static token",
		)
	}
}

func TestAddUpstream_customAuthHeaderIsNotMisclassifiedAsOAuth(t *testing.T) {
	mcpSrv := testutil.Serve(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("WWW-Authenticate", "Bearer")
		w.WriteHeader(http.StatusUnauthorized)
	})

	dir := t.TempDir()
	configtest.WriteServer(t, dir, config.ServerConfig{
		Name:      "apikeyserver",
		Transport: "http",
		URL:       mcpSrv.URL,
		Headers:   map[string]string{"X-Api-Key": "some-static-key"},
	})
	srv := newServerWithDir(t, dir)
	defer srv.Close()

	sc := loadServerConfig(t, dir, "apikeyserver")
	if err := srv.AddUpstream(context.Background(), sc); err == nil {
		t.Fatal("expected AddUpstream to return an error")
	}

	if config.IsOAuthDetected(dir, "apikeyserver") {
		t.Error("a server with any manually-configured header must never be marked oauth2")
	}
}

func TestLoginAction_repeatedAfterAToolNeedsScopes_isNewOnlyForAScopeTheOpenLoginLacks(t *testing.T) {
	for _, tc := range []struct {
		name, configured, before, after string
		wantNewLogin                    bool
		wantScopes                      string
	}{
		{name: "a scope it lacks", before: "read", after: "write", wantNewLogin: true, wantScopes: "write"},
		{name: "one of its scopes", before: "read write", after: "write", wantScopes: "read write"},
		{name: "the scope the server named when the login started", after: "connect", wantScopes: "connect"},
		{
			name: "a scope it has besides the configured ones", configured: "base",
			before: "write", after: "write", wantScopes: "base write",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newScopedToolEnv(t, strings.Fields(tc.configured)...)
			if tc.before != "" {
				e.callToolNeeding(tc.before)
			}
			first := startAuth(t, e.srv, "svc")
			e.callToolNeeding(tc.after)

			second := startAuth(t, e.srv, "svc")

			if (second != first) != tc.wantNewLogin {
				t.Errorf("login = %q after %q, want a new one: %v", second, first, tc.wantNewLogin)
			}
			if got := requestedScopes(t, second); !slices.Equal(got, sortedFields(tc.wantScopes)) {
				t.Errorf("login asks for scopes %q, want %q", got, tc.wantScopes)
			}
		})
	}
}

func TestLoginAction_aToolNeedingOtherScopesOnceTheUserApproved_leavesTheLoginToFinish(t *testing.T) {
	step := newHeldStep(t)
	e := newScopedToolEnv(t)
	holdNextTokenRequest(t, e.tokens, step)
	callbackAnswered := deliverLoginCallback(t, startAuth(t, e.srv, "svc"))
	step.awaitReached("the login to reach its token exchange")
	e.callToolNeeding("write")

	text := toolResultText(t, serve(t, e.srv, callTool("config", map[string]any{"action": "login", "server": "svc"})))

	if !strings.Contains(text, "mini is finishing it") {
		t.Fatalf("login = %q, want the approved login left to finish", text)
	}
	step.release()
	testutil.WaitForReceive(t, callbackAnswered, "the login page to answer")
	e.srv.WaitForLogins()
	login, err := auth.LoadLogin(e.dir, "svc")
	if err != nil {
		t.Fatal(err)
	}
	if login.Token.AccessToken != e.tokens.AccessToken {
		t.Error("the approved login's token wasn't saved")
	}
}

func requestedScopes(t *testing.T, authURL string) []string {
	t.Helper()
	u, err := url.Parse(authURL)
	if err != nil {
		t.Fatal(err)
	}
	return sortedFields(u.Query().Get("scope"))
}

func sortedFields(s string) []string { return slices.Sorted(strings.FieldsSeq(s)) }

type scopedToolEnv struct {
	*oauthEnv
	missingScopes atomic.Value
}

func newScopedToolEnv(t *testing.T, configured ...string) *scopedToolEnv {
	t.Helper()
	e := &scopedToolEnv{}
	e.missingScopes.Store("")
	e.oauthEnv = newOAuthEnv(t, func(string) *mcptest.Server {
		return mcptest.NewHTTP(t, mcptest.Upstream{Tools: pingTools, Intercept: e.challenge})
	})
	sc := e.serverConfig()
	sc.Auth.Scopes = configured
	configtest.WriteServer(t, e.dir, sc)
	e.saveToken("saved")
	if err := e.srv.AddUpstream(t.Context(), e.serverConfig()); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *scopedToolEnv) challenge(w http.ResponseWriter, r *http.Request) bool {
	if serveOAuthMetadata(w, r) {
		return true
	}
	if r.Header.Get("Authorization") == "" {
		w.Header().Set("WWW-Authenticate", `Bearer scope="connect"`)
		w.WriteHeader(http.StatusUnauthorized)
		return true
	}
	missing, _ := e.missingScopes.Load().(string)
	if missing == "" {
		return false
	}
	w.Header().Set("WWW-Authenticate", `Bearer error="insufficient_scope", scope="`+missing+`"`)
	w.WriteHeader(http.StatusForbidden)
	return true
}

func (e *scopedToolEnv) callToolNeeding(scopes string) {
	e.t.Helper()
	e.missingScopes.Store(scopes)
	defer e.missingScopes.Store("")
	serve(e.t, e.srv, callTool("svc__ping", nil))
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

func TestLoginAction_onceTheUserApprovedALogin_leavesItToFinish(t *testing.T) {
	for _, tc := range []struct {
		name, server, want string
		wantFailed         bool
	}{
		{name: "the same server", server: "svc", want: "The browser is back from the login to svc and mini is finishing it"},
		{
			name: "a server that needs the same port", server: "other", wantFailed: true,
			want: "because mini is finishing the login to svc; try again shortly",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, finish := newEnvWithAnApprovedLogin(t)

			text, failed := e.call(map[string]any{"action": "login", "server": tc.server})

			if failed != tc.wantFailed || !strings.Contains(text, tc.want) || strings.Contains(text, "/authorize") {
				t.Fatalf("login = %q (failed %v), want %q and no login URL", text, failed, tc.want)
			}
			finish()
			assertSvcServes(t, e.srv, "svc__ping")
		})
	}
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
