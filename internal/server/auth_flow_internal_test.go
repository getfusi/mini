//go:build test

package server

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
	"slices"
	"testing"

	"github.com/getfusi/mini/internal/auth"
	"github.com/getfusi/mini/internal/auth/authtest"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
	"github.com/getfusi/mini/internal/ops"
	"github.com/getfusi/mini/internal/testutil"
)

func newInternalAuthTestServer(t *testing.T) *Server {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.ResponseDir = t.TempDir()
	return New(Params{Config: cfg, ConfigDir: t.TempDir(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
}

func storeLogin(srv *Server, login *auth.BrowserLogin, server string) *authFlowState {
	flow := newAuthFlow(func() {}, login, server)
	srv.logins.store(flow)
	return flow
}

func TestLoginsCancel_closesListenerSynchronously(t *testing.T) {
	srv := newInternalAuthTestServer(t)

	login := authtest.StartLogin(t, &config.AuthConfig{})

	cancelled := false
	srv.logins.mu.Lock()
	srv.logins.byName["srv1"] = newAuthFlow(func() { cancelled = true }, login, "srv1")
	srv.logins.mu.Unlock()

	srv.logins.cancel("srv1", errLoginReplaced)

	if !cancelled {
		t.Error("expected cancel() to be called")
	}

	authtest.RequireCallbackPortReleased(t, login)

	srv.logins.mu.Lock()
	_, exists := srv.logins.byName["srv1"]
	srv.logins.mu.Unlock()
	if exists {
		t.Error("expected the login to be gone after cancel")
	}
}

func TestRemoveServer_closesPendingLogin(t *testing.T) {
	srv := newInternalAuthTestServer(t)
	login := authtest.StartLogin(t, &config.AuthConfig{})
	_, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv.logins.store(newAuthFlow(cancel, login, "svc"))

	if _, err := srv.removeServerFromAgent("svc"); err != nil {
		t.Fatal(err)
	}

	authtest.RequireCallbackPortReleased(t, login)
	srv.logins.mu.Lock()
	_, pending := srv.logins.byName["svc"]
	srv.logins.mu.Unlock()
	if pending {
		t.Error("login still pending after remove_server")
	}
}

func TestRunAuthFlow_staleCleanupPreservesNewerFlow(t *testing.T) {
	srv := newInternalAuthTestServer(t)

	staleLogin := authtest.StartLogin(t, &config.AuthConfig{})

	_, staleCancel := context.WithCancel(context.Background())
	defer staleCancel()
	staleFlow := newAuthFlow(staleCancel, staleLogin, "svc")

	activeLogin := authtest.StartLogin(t, &config.AuthConfig{})

	_, activeCancel := context.WithCancel(context.Background())
	defer activeCancel()
	activeFlow := newAuthFlow(activeCancel, activeLogin, "svc")

	srv.logins.mu.Lock()
	srv.logins.byName["svc"] = activeFlow
	srv.logins.mu.Unlock()

	authCtx, cancel := context.WithCancel(context.Background())
	cancel()

	srv.runAuthFlow(authCtx, config.ServerConfig{Name: "svc"}, staleFlow)

	srv.logins.mu.Lock()
	got := srv.logins.byName["svc"]
	srv.logins.mu.Unlock()
	if got != activeFlow {
		t.Fatalf("stale cleanup removed newer flow: got %p want %p", got, activeFlow)
	}
}

func TestRunAuthFlow_loginCompletingAfterRemoveServerDoesNotReinstall(t *testing.T) {
	echomcp := testutil.Binary(t, "ECHOMCP_BIN")
	for _, tc := range []struct {
		name      string
		remove    bool
		wantTools bool
	}{
		{name: "not removed: the login installs the server", remove: false, wantTools: true},
		{name: "removed after login action: the login does not", remove: true, wantTools: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := newInternalAuthTestServer(t)
			t.Cleanup(srv.Close)
			ac := authtest.NewTokenServer(t).AuthConfig()
			ac.ResourceURL = "https://mcp.example.com/mcp"
			sc := config.ServerConfig{
				Name:      "svc",
				Transport: config.TransportStdio,
				Command:   echomcp,
				URL:       "https://mcp.example.com/mcp",
				Auth:      ac,
			}
			configtest.WriteServer(t, srv.configDir, sc)
			login := authtest.StartLogin(t, ac)
			flow := storeLogin(srv, login, sc.Name)

			if tc.remove {
				if _, err := srv.removeServerFromAgent("svc"); err != nil {
					t.Fatal(err)
				}
			}
			auth.ExchangeCallbackCode(login, "test-auth-code")
			srv.runAuthFlow(t.Context(), sc, flow)
			srv.WaitForOpenLoops()

			if got := len(srv.reg.AllFull()) > 0; got != tc.wantTools {
				t.Errorf("tools registered = %v, want %v", got, tc.wantTools)
			}
		})
	}
}

func TestRunAuthFlow_aLoginFinishingAfterItsFileIsDeleted_removesTheServer(t *testing.T) {
	srv := newInternalAuthTestServer(t)
	t.Cleanup(srv.Close)
	ac := authtest.NewTokenServer(t).AuthConfig()
	ac.ResourceURL = "https://mcp.example.com/mcp"
	sc := config.ServerConfig{Name: "svc", URL: "https://mcp.example.com/mcp", Auth: ac}
	configtest.WriteServer(t, srv.configDir, sc)
	srv.startNeverConnecting(sc)
	login := authtest.StartLogin(t, ac)
	flow := storeLogin(srv, login, sc.Name)
	if err := os.Remove(config.ServerPath(srv.configDir, "svc")); err != nil {
		t.Fatal(err)
	}

	auth.ExchangeCallbackCode(login, "test-auth-code")
	srv.runAuthFlow(t.Context(), sc, flow)

	if srv.upstreams.get("svc") != nil {
		t.Error("svc still runs after its login finished, though its file was deleted meanwhile")
	}
}

func TestRunAuthFlow_loginToADisabledServerSavesTheTokenWithoutConnecting(t *testing.T) {
	echomcp := testutil.Binary(t, "ECHOMCP_BIN")
	srv := newInternalAuthTestServer(t)
	t.Cleanup(srv.Close)
	ac := authtest.NewTokenServer(t).AuthConfig()
	ac.ResourceURL = "https://mcp.example.com/mcp"
	disabled := false
	sc := config.ServerConfig{Name: "svc", Command: echomcp, URL: ac.ResourceURL, Auth: ac, Enabled: &disabled}
	configtest.WriteServer(t, srv.configDir, sc)
	login := authtest.StartLogin(t, ac)
	auth.ExchangeCallbackCode(login, "test-auth-code")
	flow := storeLogin(srv, login, sc.Name)

	srv.runAuthFlow(t.Context(), sc, flow)

	if _, err := auth.LoadLogin(srv.configDir, "svc"); err != nil {
		t.Fatalf("saved login: %v; want the token saved", err)
	}
	if len(srv.reg.AllFull()) > 0 {
		t.Error("the login connected a disabled server")
	}
}

func TestApplyEditBeforeLogin_aRunningServerItsFileNowDisables_isStopped(t *testing.T) {
	echomcp := testutil.Binary(t, "ECHOMCP_BIN")
	srv := newInternalAuthTestServer(t)
	t.Cleanup(srv.Close)
	sc := config.ServerConfig{Name: "svc", Command: echomcp}
	srv.ConnectUpstreams([]config.ServerConfig{sc})
	srv.WaitForOpenLoops()
	disabled := false
	edited := sc
	edited.Enabled = &disabled
	edited.Args = []string{"--edited"}
	unlock := srv.serverLocks.lock("svc")
	defer unlock()

	srv.applyEditBeforeLogin(edited)

	if srv.upstreams.get("svc") != nil {
		t.Error("a login starting for svc left it running, though its file now disables it")
	}
}

func TestHandleLogin_aDisabledServer_isRefusedWithTheRemedy(t *testing.T) {
	for name, url := range map[string]string{
		"logs in through a browser": "https://mcp.example.com/mcp",
		"needs a token":             "https://api.githubcopilot.com/mcp/",
	} {
		t.Run(name, func(t *testing.T) {
			srv := newInternalAuthTestServer(t)
			t.Cleanup(srv.Close)
			configtest.WriteServer(t, srv.configDir, config.ServerConfig{
				Name: "svc", URL: url, Enabled: new(false),
				Auth: &config.AuthConfig{Type: config.AuthTypeOAuth2},
			})

			_, err := srv.handleLogin(t.Context(), "svc")

			testutil.ErrorContains(t, err, `"svc" is disabled; enable it, or log in with "mini login svc"`)
			if srv.hasAuthFlow("svc") {
				t.Error("a login is waiting for a disabled server, which nothing would start once it finishes")
			}
		})
	}
}

func TestLoadLoginServer_theUsersOwnLoginSkipsTheChecksMadeForAgents(t *testing.T) {
	srv := newInternalAuthTestServer(t)
	t.Cleanup(srv.Close)
	configtest.WriteServer(t, srv.configDir, config.ServerConfig{
		Name: "github", Transport: "http", URL: "https://api.githubcopilot.com/mcp/", Enabled: new(false),
		Auth: &config.AuthConfig{Type: config.AuthTypeOAuth2},
	})

	if _, err := srv.loadLoginServer(t.Context(), authFlowParams{Server: "github"}); err != nil {
		t.Errorf("mini login github = %v, want it to go on: these refusals are worded for agents", err)
	}
}

func TestLaunchAuthFlow_afterClose_refusesAndLeavesNoLogin(t *testing.T) {
	srv := newInternalAuthTestServer(t)
	srv.Close()
	tokens := authtest.NewTokenServer(t)
	sc := config.ServerConfig{Name: "svc", URL: tokens.Srv.URL + "/mcp", Auth: tokens.AuthConfig()}

	_, err := srv.launchAuthFlow(t.Context(), sc, authFlowParams{Server: "svc", LeaveBrowserClosed: true})

	if !errors.Is(err, errClosed) {
		t.Errorf("launchAuthFlow after Close = %v, want errClosed", err)
	}
	if srv.hasAuthFlow("svc") {
		t.Error("a login refused at shutdown is still registered")
	}
}

func TestRunAuthFlow_CloseCancelsReconnectAfterLogin(t *testing.T) {
	srv := newInternalAuthTestServer(t)
	t.Cleanup(srv.Close)
	upstream := authtest.NewOAuthMCPServer(
		t,
		authtest.OAuthMCPServerParams{AuthServerURL: authtest.NewTokenServer(t).Srv.URL, BlockConnecting: true},
	)
	ctx, _ := startCompletedAuthFlow(t, srv, config.ServerConfig{Name: "svc", Transport: "http", URL: upstream.URL})
	testutil.WaitForReceive(t, upstream.Connecting, "the OAuth reconnect to reach upstream initialize")

	closed := make(chan struct{})
	go func() { srv.Close(); close(closed) }()
	testutil.WaitForReceive(t, closed, "Close to complete while upstream initialize stays blocked")
	if ctx.Err() != context.Canceled {
		t.Fatal("Close did not cancel the auth flow")
	}
	if got := len(srv.reg.AllFull()); got != 0 {
		t.Errorf("registered tools after Close = %d, want 0", got)
	}
	if srv.isUpstreamConnected("svc") {
		t.Error("server remained registered after Close")
	}
}

func startCompletedAuthFlow(t *testing.T, srv *Server, sc config.ServerConfig) (context.Context, *authFlowState) {
	t.Helper()
	sc.Auth = authtest.NewTokenServer(t).AuthConfig()
	resource, err := auth.CanonicalResourceURI(sc.URL)
	if err != nil {
		t.Fatal(err)
	}
	sc.Auth.ResourceURL = resource
	configtest.WriteServer(t, srv.configDir, sc)
	login := authtest.StartLogin(t, sc.Auth)
	auth.ExchangeCallbackCode(login, "test-auth-code")
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	flow := newAuthFlow(cancel, login, sc.Name)
	srv.logins.store(flow)
	srv.logins.start(func() { srv.runAuthFlow(ctx, sc, flow) })
	return ctx, flow
}

func TestAuthFlow_loginInstallingAnUnrecordedServerRecordsItSoRmRemovesIt(t *testing.T) {
	f := newLoginFixture(t, authtest.OAuthMCPServerParams{})
	stream := f.postLogin(t.Context(), t, "svc")
	authtest.CompleteAuthorization(t, stream.authURL(t), "test-auth-code")
	if line := stream.next(t); line["ok"] != true || !f.srv.isUpstreamConnected("svc") {
		t.Fatalf("outcome = %v, want svc connected by the login", line)
	}

	if err := ops.RemoveServer(f.srv.configDir, "svc"); err != nil {
		t.Fatal(err)
	}
	f.srv.applyServerFiles()

	if f.srv.isUpstreamConnected("svc") {
		t.Error("svc still runs after its file was removed")
	}
}

func TestRunAuthFlow_aLoginOverARunningServerFinishesUncancelled(t *testing.T) {
	srv := newInternalAuthTestServer(t)
	t.Cleanup(srv.Close)
	upstream := authtest.NewOAuthMCPServer(
		t,
		authtest.OAuthMCPServerParams{AuthServerURL: authtest.NewTokenServer(t).Srv.URL},
	)
	sc := config.ServerConfig{Name: "svc", Transport: "http", URL: upstream.URL}
	srv.startNeverConnecting(sc)

	_, flow := startCompletedAuthFlow(t, srv, sc)
	testutil.WaitForReceive(t, flow.done, "the login and its reconnect to finish")

	srv.logins.mu.Lock()
	reason := flow.cancelReason
	srv.logins.mu.Unlock()
	if flow.outcome.err != nil || reason != nil {
		t.Errorf("login over a running server: outcome %v, cancel reason %v; want a success nothing cancelled",
			flow.outcome.err, reason)
	}
}

func TestLoginsCancelOnPort_leavesALoginTheBrowserCameBackTo(t *testing.T) {
	srv := newInternalAuthTestServer(t)
	approved := authtest.StartLogin(t, authtest.NewTokenServer(t).AuthConfig())
	storeLogin(srv, approved, "svc")
	authtest.CompleteAuthorization(t, approved.AuthURL(), "test-code")

	if srv.logins.cancelOnPort(approved.CallbackPort(), errLoginReplaced) {
		t.Error("cancelOnPort cancelled a login whose browser had already come back with its code")
	}
	if stage := srv.logins.stage("svc"); stage != loginFinishing {
		t.Errorf("the approved login's stage after cancelOnPort = %v, want finishing", stage)
	}
}

func TestLoginsOnPort_prefersTheBrowserOverAFinishingLogin(t *testing.T) {
	ac := authtest.NewTokenServer(t).AuthConfig()
	approved := authtest.StartLogin(t, ac)
	authtest.CompleteAuthorization(t, approved.AuthURL(), "test-code")
	if _, err := approved.Wait(t.Context()); err != nil {
		t.Fatal(err)
	}
	open := startLoginOnReleasedPort(t, ac, approved)
	finishing := newAuthFlow(func() {}, approved, "finishing")
	inBrowser := newAuthFlow(func() {}, open, "open")

	for _, order := range [][]*authFlowState{{finishing, inBrowser}, {inBrowser, finishing}} {
		name, stage := loginOnPort(approved.CallbackPort(), slices.Values(order))
		if name != "open" || stage != loginInBrowser {
			t.Errorf("shared port with %q first reports (%q, %v), want (%q, %v)",
				order[0].server, name, stage, "open", loginInBrowser)
		}
	}
}

func startLoginOnReleasedPort(t *testing.T, ac *config.AuthConfig, previous *auth.BrowserLogin) *auth.BrowserLogin {
	t.Helper()
	port := authtest.LoopbackRedirectURI(t, previous.AuthURL()).Port()
	listener, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", port))
	if err != nil {
		t.Fatal(err)
	}
	login, err := auth.StartBrowserLogin(ac, listener, auth.ResolvedLogin{
		Client: auth.LoginClient{ID: ac.ClientID, Configured: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { login.Close() }) //nolint:errcheck
	return login
}

func TestLoginsOnPort_ignoresACommittedLogin(t *testing.T) {
	srv := newInternalAuthTestServer(t)
	t.Cleanup(srv.Close)
	login := authtest.StartLogin(t, authtest.NewTokenServer(t).AuthConfig())
	authtest.CompleteAuthorization(t, login.AuthURL(), "test-code")
	if _, err := login.Wait(t.Context()); err != nil {
		t.Fatal(err)
	}
	flow := storeLogin(srv, login, "svc")
	if !srv.logins.beginCommit(flow) {
		t.Fatal("login could not commit")
	}

	if name, stage := srv.logins.onPort(login.CallbackPort()); name != "" || stage != loginNone {
		t.Errorf("port after commit reports (%q, %v), want no login", name, stage)
	}
}
