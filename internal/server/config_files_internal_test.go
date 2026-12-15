//go:build test

package server

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/getfusi/mini/internal/auth"
	"github.com/getfusi/mini/internal/auth/authtest"
	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
	"github.com/getfusi/mini/internal/testutil"
	"github.com/getfusi/mini/internal/transport"
)

func TestApplyServerFile_skipsANameAnotherOperationHolds(t *testing.T) {
	srv := newInternalTestServer(t)
	if err := srv.AddConnection(
		t.Context(),
		config.ServerConfig{Name: "svc"},
		&transport.FakeConnection{},
	); err != nil {
		t.Fatal(err)
	}
	unlock := srv.serverLocks.lock("svc")

	srv.applyServerFile("svc")
	unlock()

	if !srv.isKnownServer("svc") {
		t.Error("applyServerFile removed svc while another operation held its name")
	}
	srv.applyServerFile("svc")
	if srv.isKnownServer("svc") {
		t.Error("applyServerFile kept svc once its name was free, want the next pass to remove it")
	}
}

func TestApplyServerFile_reconnectsAServerStoppedAtNeedsLoginOnceItsLoginIsSaved(t *testing.T) {
	srv, sc := newNeedsLoginServer(t)
	if srv.applyServerFile("svc"); srv.ToolCount("svc") != 0 || !srv.isKnownServer("svc") {
		t.Fatal("svc was touched before any login was saved")
	}

	writeLogin(t, srv)
	srv.applyServerFile("svc")
	srv.WaitForOpenLoops()

	if srv.ToolCount("svc") == 0 {
		t.Error("svc still has no tools after its login was saved, want it reconnected")
	}
	if !srv.projections.has("svc") {
		t.Errorf("svc lost its projections %v when it reconnected", sc.Projections)
	}
}

func TestApplyServerFile_aServerWhoseLoginExpiredWhileConnected_reconnectsOnceALoginIsSaved(t *testing.T) {
	srv := newInternalTestServer(t)
	sc := config.ServerConfig{Name: "svc", Command: testutil.Binary(t, "ECHOMCP_BIN")}
	configtest.WriteServer(t, srv.configDir, sc)
	srv.start(sc)
	srv.WaitForOpenLoops()
	expired := srv.upstreams.get("svc")
	srv.recordFailure(expired, needsLoginStatus{})

	writeLogin(t, srv)
	srv.applyServerFile("svc")
	srv.WaitForOpenLoops()

	if srv.upstreams.get("svc") == expired {
		t.Error("svc still runs on its expired login after a new one was saved, want it reconnected")
	}
}

func TestApplyServerFile_aLoginSavedWhileTheFileIsHalfWrittenAppliesOnceItIsComplete(t *testing.T) {
	srv, sc := newNeedsLoginServer(t)
	writeLogin(t, srv)
	testutil.WriteFile(t, config.ServerPath(srv.configDir, "svc"), "")

	srv.applyServerFile("svc")
	configtest.WriteServer(t, srv.configDir, sc)
	srv.applyServerFile("svc")

	if !connectsWithin(srv, 3*time.Second) || srv.ToolCount("svc") == 0 {
		t.Error("svc never connected: the half-written file took the place of its complete settings")
	}
}

func TestApplyServerFile_leavesAServerAtNeedsLoginWithoutANewLogin(t *testing.T) {
	srv := newInternalTestServer(t)
	writeLogin(t, srv)
	startNeedingAuth(t, srv)

	srv.applyServerFile("svc")
	srv.WaitForOpenLoops()

	if srv.ToolCount("svc") != 0 {
		t.Error("svc reconnected without a login saved since its attempt")
	}
}

func connectsWithin(srv *Server, d time.Duration) bool {
	done := make(chan struct{})
	go func() {
		srv.WaitForOpenLoops()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-time.After(d):
		return false
	}
}

func newNeedsLoginServer(t *testing.T) (*Server, config.ServerConfig) {
	t.Helper()
	srv := newInternalTestServer(t)
	return srv, startNeedingAuth(t, srv)
}

func startNeedingAuth(t *testing.T, srv *Server) config.ServerConfig {
	t.Helper()
	sc := config.ServerConfig{
		Name:        "svc",
		Command:     testutil.Binary(t, "ECHOMCP_BIN"),
		Projections: map[string]*config.ProjectionConfig{"*": {IncludeOnly: []string{"a"}}},
	}
	configtest.WriteServer(t, srv.configDir, sc)
	srv.projections.setServer("svc", sc.Projections)
	srv.startFailing(sc, transport.ErrReauthRequired)
	return sc
}

func writeLogin(t *testing.T, srv *Server) {
	t.Helper()
	testutil.WriteFile(t, auth.TokenPath(srv.configDir, "svc"), "{}")
}

func TestApplyServerFile_anEditCancelsALoginStartedForTheOldSettings(t *testing.T) {
	srv, sc := newNeedsLoginServer(t)
	browser := waitForBrowserLogin(t, srv)

	sc.Args = []string{"--moved"}
	configtest.WriteServer(t, srv.configDir, sc)
	srv.applyServerFile("svc")
	srv.WaitForOpenLoops()

	if err := srv.logins.cancelledOr(browser, nil); !errors.Is(err, errLoginSettingsEdit) {
		t.Errorf("the browser login ended with %v, want it cancelled because svc's settings changed", err)
	}
	if srv.hasAuthFlow("svc") {
		t.Error("a login for svc's old settings is still waiting after svc was edited")
	}
}

func TestApplyServerFile_aLoginSavedWhileABrowserLoginWaits_cancelsItAndReconnects(t *testing.T) {
	srv, _ := newNeedsLoginServer(t)
	browser := waitForBrowserLogin(t, srv)

	writeLogin(t, srv)
	srv.applyServerFile("svc")
	srv.WaitForOpenLoops()

	if err := srv.logins.cancelledOr(browser, nil); !errors.Is(err, errLoginSavedAnother) {
		t.Errorf("the browser login ended with %v, want it cancelled because another login was saved", err)
	}
	if srv.hasAuthFlow("svc") {
		t.Error("the browser login for svc still waits after a login saved by mini login reconnected it")
	}
	if srv.ToolCount("svc") == 0 {
		t.Error("svc has no tools after a login was saved for it, want it reconnected")
	}
}

func waitForBrowserLogin(t *testing.T, srv *Server) *authFlowState {
	t.Helper()
	login := authtest.StartLogin(t, &config.AuthConfig{
		Type:     config.AuthTypeOAuth2,
		ClientID: "c",
		AuthURL:  "https://auth.example.com/authorize",
		TokenURL: "https://auth.example.com/token",
	})
	flow := storeLogin(srv, login, "svc")
	return flow
}

func TestSettingsChanged_OAuthMiniDetectedFromA401IsNotAnEdit(t *testing.T) {
	srv := newInternalTestServer(t)
	saved := config.ServerConfig{Name: "svc", Transport: "http", URL: "https://mcp.example.com/mcp"}
	configtest.WriteServer(t, srv.configDir, saved)

	if err := config.MarkOAuthDetected(srv.configDir, "svc"); err != nil {
		t.Fatal(err)
	}
	srv.startFailing(saved, transport.ErrReauthRequired)

	loaded, _, err := config.LookupServer(srv.configDir, "svc")
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Auth == nil {
		t.Fatal("the OAuth mini detected isn't merged into the loaded config, so this test proves nothing")
	}
	if srv.settingsChanged(loaded) {
		t.Error(
			"the OAuth mini detected after a 401 reads as an edit, so the next check reconnects svc and cancels its login",
		)
	}
}

func TestSettingsChanged_aWriteToTheRunningConfigsAuthIsNotAnEdit(t *testing.T) {
	srv := newInternalTestServer(t)
	saved := config.ServerConfig{
		Name: "svc",
		URL:  "https://mcp.example.com",
		Auth: &config.AuthConfig{Type: config.AuthTypeOAuth2},
	}
	running := saved
	srv.startNeverConnecting(running)

	running.Auth.ResourceURL = "https://mcp.example.com"
	running.Auth.TokenURL = "https://auth.example.com/token"

	fresh := saved
	fresh.Auth = &config.AuthConfig{Type: config.AuthTypeOAuth2}
	if srv.settingsChanged(fresh) {
		t.Error("a write to the running config's Auth read as an edit of the file")
	}
}

func TestSameSettings(t *testing.T) {
	disabled := false
	base := config.ServerConfig{Name: "svc", URL: "https://mcp.example.com"}
	same := map[string]func(*config.ServerConfig){
		"projections": func(sc *config.ServerConfig) {
			sc.Projections = map[string]*config.ProjectionConfig{"*": {IncludeOnly: []string{"a"}}}
		},
		"broken projections": func(sc *config.ServerConfig) { sc.ProjectionsErr = &config.SourceError{} },
		"unset env":          func(sc *config.ServerConfig) { sc.UnsetEnv = errors.New("unset") },
		"enabled":            func(sc *config.ServerConfig) { sc.Enabled = &disabled },
	}
	for name, edit := range same {
		edited := base
		edit(&edited)
		if !sameSettings(base, edited) {
			t.Errorf("%s: want no reconnect for a change that applies without one", name)
		}
	}
	trusted := base
	trusted.AgentAdded = true
	if sameSettings(base, trusted) {
		t.Error("agent_added: want a reconnect, so trusting a server starts it")
	}
}

func TestClose_stopsTheConfigReloadLoop(t *testing.T) {
	srv := newInternalTestServer(t)
	fc := clock.NewFake()
	srv.clock = fc
	srv.StartConfigReload(context.Background())
	if err := fc.BlockUntilContext(t.Context(), 1); err != nil {
		t.Fatal("the reload loop never started its ticker:", err)
	}

	srv.Close()

	stopped, cancel := context.WithCancel(t.Context())
	cancel()
	if fc.BlockUntilContext(stopped, 1) == nil {
		t.Error("the reload loop's ticker is still running after Close")
	}
}

func TestNameLocks_aFailedTryLockLeavesNoReference(t *testing.T) {
	var locks nameLocks
	unlock := locks.lock("svc")

	if _, ok := locks.tryLock("svc"); ok {
		t.Fatal("tryLock took a name another caller holds")
	}
	unlock()

	if len(locks.locks) != 0 {
		t.Errorf("locks = %v after every caller left, want none", locks.locks)
	}
	unlock, ok := locks.tryLock("svc")
	if !ok {
		t.Fatal("tryLock failed on a free name")
	}
	unlock()
}

func TestBackgroundLoop_stopCancelsTheLoopAndWaitsForIt(t *testing.T) {
	var loop backgroundLoop
	exited := false
	loop.start(context.Background(), func(ctx context.Context) {
		<-ctx.Done()
		exited = true
	})

	stopped := make(chan struct{})
	go func() {
		loop.stop()
		close(stopped)
	}()

	testutil.WaitForReceive(t, stopped, "stop to end a loop that runs until its context is canceled")
	if !exited {
		t.Error("stop returned before the loop exited")
	}
}

func TestBackgroundLoop_startAfterStopDoesNotRun(t *testing.T) {
	var loop backgroundLoop
	loop.stop()

	ran := false
	loop.start(context.Background(), func(context.Context) { ran = true })
	loop.stop()

	if ran {
		t.Error("a loop started after stop ran, so it would outlive Close")
	}
}

func TestSetPermissions(t *testing.T) {
	hidePing := &config.PermissionsConfig{Hidden: []string{"ping"}}
	running := func(t *testing.T) (*Server, *upstreamServer) {
		t.Helper()
		srv := newInternalTestServer(t)
		conn := &transport.FakeConnection{Tools: []transport.ToolDefinition{{Name: "ping"}, {Name: "pong"}}}
		if err := srv.AddConnection(t.Context(), config.ServerConfig{Name: "svc"}, conn); err != nil {
			t.Fatal(err)
		}
		return srv, srv.upstreams.get("svc")
	}

	t.Run("a hidden tool stays hidden when the tools are published again", func(t *testing.T) {
		srv, u := running(t)

		u.setPermissions(srv, hidePing)
		if !srv.reg.ConsumeListingChange() {
			t.Fatal("hiding a listed tool reported no change to what agents see")
		}
		u.republishTools(srv)

		if got := srv.ToolCount("svc"); got != 1 {
			t.Errorf("svc lists %d tools after a republish, want 1 with ping hidden", got)
		}
	})
	t.Run("hiding a tool the server doesn't offer changes nothing agents see", func(t *testing.T) {
		srv, u := running(t)

		u.setPermissions(srv, &config.PermissionsConfig{Hidden: []string{"absent"}})
		if srv.reg.ConsumeListingChange() {
			t.Error("hiding an absent tool reported a change, which would notify agents for nothing")
		}
	})
	t.Run("a stopped incarnation publishes nothing", func(t *testing.T) {
		srv, u := running(t)
		u.beginStop()

		u.setPermissions(srv, hidePing)
		if srv.reg.ConsumeListingChange() || srv.ToolCount("svc") != 2 {
			t.Errorf("a stopped svc took the edit: %d tools listed, want its 2 left as they were", srv.ToolCount("svc"))
		}
	})
}

func TestApplyServerFile_keepsANameSavedAgainSinceTheServerSetWasLoaded(t *testing.T) {
	srv := newInternalTestServer(t)
	saved := config.ServerConfig{Name: "svc", Command: "run"}
	if err := srv.AddConnection(t.Context(), saved, &transport.FakeConnection{}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(srv.configDir, "servers", "svc.yaml")
	configtest.WriteServer(t, srv.configDir, saved)

	srv.applyServerFile("svc")
	if !srv.isKnownServer("svc") {
		t.Error("applyServerFile dropped svc while its file is saved, enabled and unchanged")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	srv.applyServerFile("svc")
	if srv.isKnownServer("svc") {
		t.Error("applyServerFile kept svc after its file was deleted")
	}
}

func TestReloadServerFiles_waitsForABusyServerThenAppliesItsAlias(t *testing.T) {
	srv := newInternalTestServer(t)
	installAliasedPing(t, srv, "old")
	unlock := srv.serverLocks.lock("svc")
	var reply any
	done := make(chan struct{})
	go func() { defer close(done); reply, _ = srv.reloadServerFiles() }()
	waitUntil(
		t,
		"reload waits for svc or finishes",
		func() bool { return srv.NameLockCallers("svc") == 2 || isClosed(done) },
	)

	if isClosed(done) {
		t.Error("reload finished while svc was busy, skipping its edit")
	}
	twoRules := svcWithPingAlias("run", "check")
	twoRules.Projections["pong"] = &config.ProjectionConfig{IncludeOnly: []string{"a"}}
	configtest.WriteServer(t, srv.configDir, twoRules)
	unlock()
	<-done

	want := map[string]any{"ok": true, "loaded": map[string]int{"svc": 2}}
	if !reflect.DeepEqual(reply, want) {
		t.Errorf("reload reply = %v, want %v", reply, want)
	}
	if got := registeredToolNames(srv); !slices.Equal(got, []string{"svc.check"}) {
		t.Errorf("tools after reload = %v, want [svc.check]", got)
	}
}

func TestBrokenServerOutcome_keepsTheConfigOfAServerMiniLoadedBefore(t *testing.T) {
	srv := newInternalTestServer(t)
	srv.startNeverConnecting(config.ServerConfig{Name: "unconnected", Command: "run"})

	if got := srv.brokenServerOutcome("unconnected"); got != "keeping the config it last loaded" {
		t.Errorf("outcome for a configured server with no upstream = %q, want its last config kept", got)
	}
	if got := srv.brokenServerOutcome("never-started"); got != "skipping the server" {
		t.Errorf("outcome for a server mini never started = %q, want it skipped", got)
	}
}
