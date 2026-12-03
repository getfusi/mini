//go:build test

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/getfusi/mini/internal/auth"
	"github.com/getfusi/mini/internal/auth/authtest"
	"github.com/getfusi/mini/internal/auth/provider"
	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
	"github.com/getfusi/mini/internal/invoke"
	"github.com/getfusi/mini/internal/testutil"
	"github.com/getfusi/mini/internal/transport"
)

func newInstallTestServer(t *testing.T) *Server {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.ResponseDir = t.TempDir()
	srv := New(Params{Config: cfg, ConfigDir: t.TempDir(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	t.Cleanup(srv.Close)
	return srv
}

func TestApplyServerFile_keepsANameSavedAgainSinceTheServerSetWasLoaded(t *testing.T) {
	srv := newInstallTestServer(t)
	if err := srv.AddConnection(
		t.Context(),
		config.ServerConfig{Name: "svc"},
		&transport.FakeConnection{},
	); err != nil {
		t.Fatal(err)
	}
	saved := config.ServerConfig{Name: "svc", Command: "run"}
	srv.recordConfigServers([]config.ServerConfig{saved})
	path := filepath.Join(srv.configDir, "servers", "svc.yaml")
	configtest.WriteServer(t, srv.configDir, saved)

	if srv.applyServerFile("svc") {
		t.Error("applyServerFile dropped svc while its file is saved, enabled and unchanged")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if !srv.applyServerFile("svc") {
		t.Error("applyServerFile kept svc after its file was deleted")
	}
}

func TestAddConnection_readsLiveAliasesWhileSetProjectionWritesThem(t *testing.T) {
	srv := newInstallTestServer(t)
	srv.replaceProjections(
		map[string]map[string]*config.ProjectionConfig{"svc": {"getData": {Alias: "fetch"}}},
		config.Servers{},
	)
	tools := []transport.ToolDefinition{{Name: "getData", InputSchema: json.RawMessage(`{}`)}}
	var wg sync.WaitGroup
	wg.Go(func() {
		for i := range 100 {
			srv.publishServerProjection("svc", fmt.Sprintf("tool%d", i), &config.ProjectionConfig{})
		}
	})
	wg.Go(func() {
		for range 20 {
			if err := srv.AddConnection(
				t.Context(),
				config.ServerConfig{Name: "svc"},
				&transport.FakeConnection{Tools: tools},
			); err != nil {
				t.Error(err)
			}
		}
	})
	wg.Wait()
}

func TestAddConnection_namesToolsByTheLiveProjections(t *testing.T) {
	tools := []transport.ToolDefinition{{Name: "getData", InputSchema: json.RawMessage(`{}`)}}
	aliased := map[string]*config.ProjectionConfig{"getData": {Alias: "fetch"}}
	install := func(t *testing.T, srv *Server, sc config.ServerConfig) {
		t.Helper()
		if err := srv.AddConnection(t.Context(), sc, &transport.FakeConnection{Tools: tools}); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("a new server takes its config's projections", func(t *testing.T) {
		srv := newInstallTestServer(t)

		install(t, srv, config.ServerConfig{Name: "svc", Projections: aliased})

		if got := registeredToolNames(srv); !slices.Equal(got, []string{"svc.fetch"}) {
			t.Errorf("tools = %v, want [svc.fetch]", got)
		}
	})
	t.Run("a reinstall whose config's projections failed to load keeps the live ones", func(t *testing.T) {
		srv := newInstallTestServer(t)
		srv.replaceProjections(map[string]map[string]*config.ProjectionConfig{"svc": aliased}, config.Servers{})
		reloaded := config.ServerConfig{
			Name:           "svc",
			ProjectionsErr: &config.SourceError{ServerName: "svc", Err: errors.New("parse failed")},
		}

		install(t, srv, reloaded)

		if got := registeredToolNames(srv); !slices.Equal(got, []string{"svc.fetch"}) {
			t.Errorf(
				"tools = %v, want [svc.fetch]: a reinstall, like finishing an OAuth login, must not drop the kept alias",
				got,
			)
		}
	})
}

func TestRemoveServerFromAgent_anAddOfTheNameWaitsUntilTheRemoveFinishes(t *testing.T) {
	srv := newInstallTestServer(t)
	srv.cfg.DangerousAllowPrivateURLs = true
	configtest.WriteServer(t, srv.configDir, config.ServerConfig{
		Name:      "svc",
		Transport: "http",
		URL:       "http://127.0.0.1:1/mcp",
	})
	resume := pauseDetaching(t, srv)
	removed := make(chan struct{})
	go func() { defer close(removed); _, _ = srv.removeServerFromAgent("svc") }() // the outcome checked is the add's
	waitUntil(t, "the remove holds svc", func() bool { return srv.NameLockHeld("svc") })

	added := make(chan struct{})
	go func() {
		defer close(added)
		_, _ = srv.addServerFromAgent(context.Background(), agentServerRequest{config: &config.ServerConfig{
			Name:      "svc",
			Transport: "http",
			URL:       "http://127.0.0.1:1/mcp",
		}}) // fails to connect either way
	}()
	waitUntil(
		t,
		"the add waits for svc or finishes",
		func() bool { return srv.NameLockCallers("svc") == 2 || isClosed(added) },
	)
	addFinishedMidRemove := isClosed(added)
	resume()
	<-removed
	<-added

	if addFinishedMidRemove {
		t.Error("add_server of svc ran while remove_server of svc was still in progress")
	}
}

func TestStartAuth_waitsUntilAnAddOrRemoveOfTheNameFinishes(t *testing.T) {
	srv := newInstallTestServer(t)
	unlock := sync.OnceFunc(srv.serverNames.lock("svc"))
	t.Cleanup(unlock)

	started := make(chan struct{})
	go func() { defer close(started); _, _ = srv.handleStartAuth(t.Context(), "svc") }() // svc isn't saved, so it fails either way
	waitUntil(
		t,
		"start_auth waits for svc or finishes",
		func() bool { return srv.NameLockCallers("svc") == 2 || isClosed(started) },
	)
	startedMidChange := isClosed(started)
	unlock()
	<-started

	if startedMidChange {
		t.Error(
			"start_auth for svc ran while an add_server or remove_server of svc held it, so it could write files the remove deletes",
		)
	}
}

func TestChangeSavedFiles_keepsSetProjectionOutUntilTheChangeFinishes(t *testing.T) {
	srv := newInstallTestServer(t)

	_ = srv.changeSavedFiles(func() error {
		if srv.persistMu.TryLock() {
			srv.persistMu.Unlock()
			t.Error("set_projection could save svc.yaml during the change, racing with a remove")
		}
		return nil
	})
}

func TestAddServerFromAgent_aTokenRefreshForTheNamesEarlierServerLeavesNoToken(t *testing.T) {
	echomcp := testutil.Binary(t, "ECHOMCP_BIN")
	srv := newInstallTestServer(t)
	srv.cfg.DangerousAllowRuntimeStdio = true
	finishRefresh, refreshed := startTokenRefresh(t, srv)

	resume := pauseDetaching(t, srv)
	added := make(chan error, 1)
	go func() {
		_, err := srv.addServerFromAgent(
			context.Background(),
			agentServerRequest{config: &config.ServerConfig{Name: "svc", Command: echomcp}},
		)
		added <- err
	}()
	waitUntil(t, "the add holds svc", func() bool { return srv.NameLockHeld("svc") })
	finishRefresh()
	testutil.WaitForReceive(t, refreshed, "the refresh to save its token")
	resume()

	if err := <-added; err != nil {
		t.Fatal(err)
	}
	if _, err := auth.LoadLogin(srv.configDir, "svc"); !auth.IsNotFound(err) {
		t.Errorf(
			"token after add_server: %v, want none: the earlier svc's refresh saved it after the add cleared it",
			err,
		)
	}
}

func isClosed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

func waitUntil(t *testing.T, what string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting until %s", what)
		}
		runtime.Gosched()
	}
}

func TestRetryOpenAfter_stopsForFailuresARetryCantFix(t *testing.T) {
	srv := newInstallTestServer(t)
	refused := fmt.Errorf("connect to svc: svc: %w", invoke.ErrAgentCommandNotAllowed)

	if srv.retryOpenAfter(srv.startupInstall(config.ServerConfig{Name: "svc"}), refused, time.Second) {
		t.Error("startup retries a command dangerous_allow_runtime_stdio doesn't allow, so it warns forever")
	}
	unset := fmt.Errorf(
		"connect to svc: %w",
		&config.UnsetEnvError{Field: "headers.Authorization", Names: []string{"GITHUB_TOKEN"}},
	)
	if srv.retryOpenAfter(srv.startupInstall(config.ServerConfig{Name: "svc"}), unset, time.Second) {
		t.Error("startup retries a server whose environment variable isn't set, which a retry can't fix")
	}
	if !srv.retryOpenAfter(
		srv.startupInstall(config.ServerConfig{Name: "svc"}),
		errors.New("connection refused"),
		time.Second,
	) {
		t.Error("startup gave up on an ordinary connect failure")
	}
}

func TestRollBackAdd_reportsAServerItCouldNotRemove(t *testing.T) {
	srv := newInstallTestServer(t)

	want := "svc is still saved, so mini will keep trying to connect it; remove it with remove_server"
	if err := srv.rollBackAdd("svc"); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("rollBackAdd = %v, want %q", err, want)
	}
}

func TestRemoveServerFromAgent_reportsAServerItCouldNotRemove(t *testing.T) {
	srv := newInstallTestServer(t)
	undeletable := filepath.Join(config.ServerPath(srv.configDir, "svc"), "keep")
	testutil.WriteFile(t, undeletable, "")

	_, err := srv.removeServerFromAgent("svc")

	want := "svc is still saved, so mini will connect it again; try remove_server again"
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("removeServerFromAgent = %v, want %q", err, want)
	}
}

func TestRemoveServerFromAgent_aTokenRefreshFinishingMidRemoveLeavesNoToken(t *testing.T) {
	srv := newInstallTestServer(t)
	configtest.WriteServer(t, srv.configDir, config.ServerConfig{
		Name:      "svc",
		Transport: "http",
		URL:       "http://127.0.0.1:1/mcp",
	})
	finishRefresh, refreshed := startTokenRefresh(t, srv)

	resume := pauseDetaching(t, srv)
	removed := make(chan struct{})
	go func() { defer close(removed); _, _ = srv.removeServerFromAgent("svc") }()
	waitUntil(t, "the remove holds svc", func() bool { return srv.NameLockHeld("svc") })
	finishRefresh()
	testutil.WaitForReceive(t, refreshed, "the refresh to save its token")
	resume()
	<-removed

	if _, err := auth.LoadLogin(srv.configDir, "svc"); !auth.IsNotFound(err) {
		t.Errorf("token after remove_server: %v, want none: a refresh that finished mid-remove saved it back", err)
	}
}

// pauseDetaching holds an add or a remove at its first step, detaching the name, which takes logins.mu.
func pauseDetaching(t *testing.T, srv *Server) (resume func()) {
	t.Helper()
	srv.logins.mu.Lock()
	resume = sync.OnceFunc(srv.logins.mu.Unlock)
	t.Cleanup(resume) // closing the server needs logins.mu, even when the test stops early
	return resume
}

// startTokenRefresh returns once the refresh waits on the token endpoint, where it stays until finish.
func startTokenRefresh(t *testing.T, srv *Server) (finish func(), refreshed <-chan struct{}) {
	t.Helper()
	login, refreshReached, finish := expiredLoginProvider(t, srv)
	done := make(chan struct{})
	go func() { defer close(done); _, _ = login.Authorization(context.Background()) }() // the refresh's outcome is read from disk
	testutil.WaitForReceive(t, refreshReached, "the token refresh to reach the endpoint")
	return finish, done
}

func expiredLoginProvider(
	t *testing.T,
	srv *Server,
) (login transport.AuthorizationProvider, refreshReached <-chan struct{}, finish func()) {
	t.Helper()
	epoch := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	endpoint, refreshReached, finish := gatedTokenEndpoint(t)
	sc := config.ServerConfig{
		Name: "svc",
		URL:  endpoint + "/mcp",
		Auth: &config.AuthConfig{
			Type:     config.AuthTypeOAuth2,
			Issuer:   endpoint,
			ClientID: "c",
			TokenURL: endpoint + "/token",
		},
	}
	authtest.SaveToken(t, authtest.TokenFile{
		ConfigDir: srv.configDir, ServerName: "svc", Server: sc,
		Token: &oauth2.Token{AccessToken: "old", RefreshToken: "r", Expiry: epoch.Add(-time.Second)},
	})
	login, err := srv.providerRegistry.GetOrCreate(provider.Params{
		AuthConfig: sc.Auth,
		ConfigDir:  srv.configDir,
		ServerName: "svc",
		ServerURL:  sc.URL,
		Clock:      clock.NewFakeAt(epoch),
	})
	if err != nil {
		t.Fatal(err)
	}
	return login, refreshReached, finish
}

func TestCommitAndReplace_savesTheTokenOnlyForALoginNotCancelled(t *testing.T) {
	sc := config.ServerConfig{
		Name: "svc", Transport: "http", URL: "http://127.0.0.1:1/mcp",
		Auth: &config.AuthConfig{Type: config.AuthTypeOAuth2, ClientID: "c", TokenURL: "http://127.0.0.1:1/token"},
	}
	startLogin := func(t *testing.T, srv *Server) *authFlowState {
		t.Helper()
		flow := storeLogin(srv, authtest.StartLogin(t, &config.AuthConfig{}), "svc")
		return flow
	}

	t.Run("a login whose server is still there saves its token", func(t *testing.T) {
		srv := newInstallTestServer(t)
		flow := startLogin(t, srv)

		if _, err := srv.commitAndReplace(sc, flow, loginWith(t, sc, "fresh")); err != nil {
			t.Fatal(err)
		}

		if saved, err := auth.LoadLogin(srv.configDir, "svc"); err != nil || saved.Token.AccessToken != "fresh" {
			t.Errorf("saved login = %v, %v; want token fresh", saved, err)
		}
	})
	t.Run("a login that finishes after its server was removed saves nothing", func(t *testing.T) {
		srv := newInstallTestServer(t)
		startedBeforeTheRemove := startLogin(t, srv)
		unlock := srv.serverNames.lock("svc")
		srv.remove("svc", retireRemoved)
		unlock()

		_, err := srv.commitAndReplace(sc, startedBeforeTheRemove, loginWith(t, sc, "late"))

		if !errors.Is(err, errLoginCancelled) {
			t.Errorf("commit = %v, want errLoginCancelled", err)
		}
		if _, err := auth.LoadLogin(srv.configDir, "svc"); !auth.IsNotFound(err) {
			t.Errorf("token after a refused commit: %v, want none", err)
		}
	})
	t.Run("a login waiting on the name's lock while a remove holds it saves nothing", func(t *testing.T) {
		srv := newInstallTestServer(t)
		flow := startLogin(t, srv)
		unlock := srv.serverNames.lock("svc")
		committed := testutil.RunInBackground(func() error {
			_, err := srv.commitAndReplace(sc, flow, loginWith(t, sc, "late"))
			return err
		})
		waitUntil(t, "the login to wait on svc's lock", func() bool { return srv.NameLockCallers("svc") >= 2 })

		srv.remove("svc", retireRemoved)
		unlock()

		if err := testutil.WaitForReceive(t, committed, "the login's commit"); !errors.Is(err, errLoginCancelled) {
			t.Errorf("commit = %v, want errLoginCancelled", err)
		}
		if _, err := auth.LoadLogin(srv.configDir, "svc"); !auth.IsNotFound(err) {
			t.Errorf("token after a remove the login waited behind: %v, want none", err)
		}
	})
}

func loginWith(t *testing.T, sc config.ServerConfig, accessToken string) *auth.Login {
	t.Helper()
	return authtest.LoginFor(t, sc, &oauth2.Token{AccessToken: accessToken})
}

func gatedTokenEndpoint(t *testing.T) (url string, reached <-chan struct{}, finish func()) {
	t.Helper()
	endpoint := authtest.NewTokenServer(t)
	ready, gate := make(chan struct{}), make(chan struct{})
	endpoint.Mu.Lock()
	endpoint.HoldReady, endpoint.HoldGate = ready, gate
	endpoint.Mu.Unlock()
	finish = sync.OnceFunc(func() { close(gate) })
	t.Cleanup(finish)
	return endpoint.Srv.URL, ready, finish
}

func TestRetryOpenAfter_aURLWithCredentials_logsItWithoutThem(t *testing.T) {
	var logs bytes.Buffer
	cfg := config.DefaultConfig()
	cfg.ResponseDir = t.TempDir()
	srv := New(Params{Config: cfg, ConfigDir: t.TempDir(), Logger: slog.New(slog.NewTextHandler(&logs, nil))})
	t.Cleanup(srv.Close)
	failed := fmt.Errorf("connect to svc: %w", &url.Error{
		Op:  "Post",
		URL: "http://demo:***@127.0.0.1:1/mcp?api_key=SECRETKEY",
		Err: errors.New("connection reset"),
	})

	srv.retryOpenAfter(srv.startupInstall(config.ServerConfig{Name: "svc"}), failed, time.Second)

	if got := logs.String(); strings.Contains(got, "SECRETKEY") || strings.Contains(got, "demo:") ||
		!strings.Contains(got, "http://127.0.0.1:1/mcp") {
		t.Fatalf("log = %q, want the URL's scheme, host and path with no query or userinfo", got)
	}
}
