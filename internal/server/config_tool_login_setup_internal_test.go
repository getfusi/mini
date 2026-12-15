//go:build test

package server

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/getfusi/mini/internal/auth"
	"github.com/getfusi/mini/internal/auth/authtest"
	"github.com/getfusi/mini/internal/auth/provider"
	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
	"github.com/getfusi/mini/internal/testutil"
	"github.com/getfusi/mini/internal/transport"
)

func TestConfigureLogin_canceledRequestSkipsDiscovery(t *testing.T) {
	var requests atomic.Int32
	upstream := testutil.Serve(t, func(http.ResponseWriter, *http.Request) { requests.Add(1) })
	srv := newInternalAuthTestServer(t)
	t.Cleanup(srv.Close)
	configtest.WriteServer(t, srv.configDir, config.ServerConfig{
		Name: "svc", URL: upstream.URL,
		Auth: authConfigWithFreeCallbackPort(t, &config.AuthConfig{Type: config.AuthTypeOAuth2}),
	})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := configureLoginAction(ctx, srv)

	if !errors.Is(err, context.Canceled) || requests.Load() != 0 || authFlow(srv, "svc") != nil {
		t.Fatalf("login action error=%v discovery requests=%d flow=%v", err, requests.Load(), authFlow(srv, "svc"))
	}
}

func TestConfigureLogin_canceledDiscoveryLeavesNoFlow(t *testing.T) {
	srv := newInternalAuthTestServer(t)
	t.Cleanup(srv.Close)
	cancel, started, result := startStalledAuthSetup(t, srv)
	testutil.WaitForReceive(t, started, "the discovery request")

	cancel()

	err := testutil.WaitForReceive(t, result, "login action to return without waiting for the stalled handler")
	if !errors.Is(err, context.Canceled) || authFlow(srv, "svc") != nil {
		t.Fatalf("login action error=%v flow=%v", err, authFlow(srv, "svc"))
	}
}

func TestConfigureLogin_handoffSurvivesRequestCancellationAndCloseJoins(t *testing.T) {
	srv := newInternalAuthTestServer(t)
	t.Cleanup(srv.Close)
	srv.cfg.DisableLoginBrowserOpen = true
	tokenServer := authtest.NewTokenServer(t)
	upstream := authtest.NewOAuthMCPServer(
		t,
		authtest.OAuthMCPServerParams{AuthServerURL: tokenServer.Srv.URL, BlockConnecting: true},
	)
	configtest.WriteServer(t, srv.configDir, config.ServerConfig{
		Name: "svc", Transport: "http", URL: upstream.URL,
		Auth: authConfigWithFreeCallbackPort(t, tokenServer.AuthConfig()),
	})
	ctx, cancel := context.WithCancel(t.Context())
	_, err := configureLoginAction(ctx, srv)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	flow := authFlow(srv, "svc")
	if flow == nil {
		t.Fatal("login action did not register the OAuth flow")
	}
	auth.ExchangeCallbackCode(flow.login, "test-auth-code")
	testutil.WaitForReceive(
		t,
		upstream.Connecting,
		"the OAuth reconnect to start after the configure request was canceled",
	)
	closed := make(chan struct{})
	go func() { srv.Close(); close(closed) }()
	testutil.WaitForReceive(t, closed, "Close to cancel and join the handed-off OAuth flow")
	if authFlow(srv, "svc") != nil {
		t.Fatal("OAuth flow remained registered after Close")
	}
}

func startStalledAuthSetup(t *testing.T, srv *Server) (context.CancelFunc, <-chan struct{}, <-chan error) {
	t.Helper()
	started, release := make(chan struct{}, 1), make(chan struct{})
	upstream := testutil.Serve(t, func(http.ResponseWriter, *http.Request) {
		started <- struct{}{}
		<-release
	})
	configtest.WriteServer(t, srv.configDir, config.ServerConfig{
		Name: "svc", URL: upstream.URL,
		Auth: authConfigWithFreeCallbackPort(t, &config.AuthConfig{Type: config.AuthTypeOAuth2}),
	})
	ctx, cancel := context.WithCancel(t.Context())
	result, done := make(chan error, 1), make(chan struct{})
	go func() { _, err := configureLoginAction(ctx, srv); result <- err; close(done) }()
	t.Cleanup(func() {
		close(release)
		testutil.WaitForReceive(t, done, "login action to finish after discovery is released")
	})
	t.Cleanup(cancel)
	return cancel, started, result
}

func configureLoginAction(ctx context.Context, srv *Server) (any, error) {
	return srv.handleConfigure(ctx, json.RawMessage(`{"action":"login","server":"svc"}`), nil)
}

func authFlow(srv *Server, name string) *authFlowState {
	srv.logins.mu.Lock()
	defer srv.logins.mu.Unlock()
	return srv.logins.byName[name]
}

func authConfigWithFreeCallbackPort(t *testing.T, ac *config.AuthConfig) *config.AuthConfig {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ac.CallbackPort = listener.Addr().(*net.TCPAddr).Port
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	return ac
}

func TestRemoveServerFromAgent_nameInAnotherCase_forgetsTheSavedNamesProvider(t *testing.T) {
	srv := newInternalTestServer(t)
	err := srv.AddConnection(t.Context(), config.ServerConfig{Name: "github"}, &transport.FakeConnection{})
	if err != nil {
		t.Fatal(err)
	}
	params := provider.Params{
		AuthConfig: &config.AuthConfig{
			Type:     config.AuthTypeOAuth2,
			ClientID: "c",
			TokenURL: "http://127.0.0.1:1/token",
		},
		ConfigDir:  srv.configDir,
		ServerName: "github",
		ServerURL:  "http://127.0.0.1:1/mcp",
		Clock:      clock.NewFake(),
	}
	before, err := srv.providerRegistry.GetOrCreate(params)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := srv.removeServerFromAgent("GitHub"); err != nil {
		t.Fatal(err)
	}

	if after, err := srv.providerRegistry.GetOrCreate(params); err != nil || after == before {
		t.Errorf("GetOrCreate(github) after remove_server(GitHub) = the old provider (%v), want it forgotten", err)
	}
}

func TestLoginAction_waitsUntilAnAddOrRemoveOfTheNameFinishes(t *testing.T) {
	srv := newInternalTestServer(t)
	unlock := sync.OnceFunc(srv.serverLocks.lock("svc"))
	t.Cleanup(unlock)

	started := make(chan struct{})
	go func() { defer close(started); _, _ = srv.handleLogin(t.Context(), "svc") }() // svc isn't saved, so it fails either way
	waitUntil(
		t,
		"login action waits for svc or finishes",
		func() bool { return srv.NameLockCallers("svc") == 2 || isClosed(started) },
	)
	startedMidChange := isClosed(started)
	unlock()
	<-started

	if startedMidChange {
		t.Error(
			"login action for svc ran while an add_server or remove_server of svc held it, so it could write files the remove deletes",
		)
	}
}
