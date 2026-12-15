//go:build test

package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"testing"

	"github.com/getfusi/mini/internal/auth/authtest"
	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/testutil"
	"github.com/getfusi/mini/internal/transport"
)

func TestReplace_duringBackoff_endsTheOldRetryBeforeReturning(t *testing.T) {
	srv, fc := newRetryTestServer(t)
	old := startRetrying(t, srv, fc)
	unlock := srv.serverLocks.lock("svc")
	defer unlock()

	srv.replace("svc", srv.newUpstreamServer(unavailableServer(t)))

	if old.isOpenLoopRunning() {
		t.Error("replace returned while the old svc still retries its connect")
	}
}

func TestReplace_underAFreeName_leavesALoginStartedForItRunning(t *testing.T) {
	srv, _ := newRetryTestServer(t)
	login := authtest.StartLogin(t, &config.AuthConfig{})
	flow := storeLogin(srv, login, "svc")
	unlock := srv.serverLocks.lock("svc")
	defer unlock()

	srv.replace("svc", srv.newUpstreamServer(unavailableServer(t)))

	if srv.logins.cancelledOr(flow, nil) != nil {
		t.Error("svc starting under its free name ended the login started for it, which could no longer save its token")
	}
}

func TestReplaceConnected_afterClose_refusesAndClosesTheConn(t *testing.T) {
	srv, _ := newRetryTestServer(t)
	srv.Close()
	conn := &transport.FakeConnection{}

	err := srv.replaceConnected(srv.newUpstreamServer(config.ServerConfig{Name: "svc"}), connected{conn: conn})

	if !errors.Is(err, errClosed) {
		t.Errorf("replaceConnected after Close = %v, want errClosed", err)
	}
	if !conn.Closed {
		t.Error("the refused connection was left open")
	}
}

func TestAddConnection_readsLiveAliasesWhileSetProjectionWritesThem(t *testing.T) {
	srv := newInternalTestServer(t)
	srv.projections.replaceAll(
		map[string]map[string]*config.ProjectionConfig{"svc": {"getData": {Alias: "fetch"}}},
		config.Servers{},
	)
	tools := []transport.ToolDefinition{{Name: "getData", InputSchema: json.RawMessage(`{}`)}}
	var wg sync.WaitGroup
	wg.Go(func() {
		for i := range 100 {
			srv.projections.set("svc", fmt.Sprintf("tool%d", i), &config.ProjectionConfig{})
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
		srv := newInternalTestServer(t)

		install(t, srv, config.ServerConfig{Name: "svc", Projections: aliased})

		if got := registeredToolNames(srv); !slices.Equal(got, []string{"svc.fetch"}) {
			t.Errorf("tools = %v, want [svc.fetch]", got)
		}
	})
	t.Run("a reinstall whose config's projections failed to load keeps the live ones", func(t *testing.T) {
		srv := newInternalTestServer(t)
		srv.projections.replaceAll(map[string]map[string]*config.ProjectionConfig{"svc": aliased}, config.Servers{})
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

func TestClose_endsAStartupRetry(t *testing.T) {
	srv, fc := newRetryTestServer(t)
	retrying := startRetrying(t, srv, fc)

	srv.Close()

	if retrying.isOpenLoopRunning() {
		t.Error("Close returned while svc still retries its connect")
	}
}

func TestConnectUpstreams_afterClose_startsNothing(t *testing.T) {
	srv, _ := newRetryTestServer(t)
	srv.Close()

	srv.ConnectUpstreams([]config.ServerConfig{unavailableServer(t)})

	if srv.upstreams.get("svc") != nil {
		t.Error("a startup connect after Close started svc, which nothing would stop")
	}
}

func TestAddConnection_afterClose_refusesAndClosesTheConn(t *testing.T) {
	srv, _ := newRetryTestServer(t)
	srv.Close()
	conn := &transport.FakeConnection{}

	err := srv.AddConnection(t.Context(), config.ServerConfig{Name: "svc"}, conn)

	if !errors.Is(err, errClosed) {
		t.Errorf("AddConnection after Close = %v, want errClosed", err)
	}
	if !conn.Closed {
		t.Error("the refused connection was left open")
	}
}

func TestStop_aConnectionWhoseCloseWaitsOnATokenRefresh_endsPromptly(t *testing.T) {
	for name, stop := range map[string]func(srv *Server){
		"remove_server": func(srv *Server) { _, _ = srv.removeServerFromAgent("svc") },
		"Close":         func(srv *Server) { srv.Close() },
	} {
		t.Run(name, func(t *testing.T) {
			srv := newInternalTestServer(t)
			conn := &refreshingOnClose{FakeConnection: &transport.FakeConnection{}}
			if err := srv.AddConnection(t.Context(), config.ServerConfig{Name: "svc"}, conn); err != nil {
				t.Fatal(err)
			}
			conn.login, _, _ = expiredLoginProvider(t, srv)

			stopped := make(chan struct{})
			go func() { defer close(stopped); stop(srv) }()

			testutil.WaitForReceive(t, stopped, name+" to end svc while closing it waits on a token refresh")
		})
	}
}

// refreshingOnClose stands in for an HTTP connection whose Close waits for a notification listener
// that is refreshing the token.
type refreshingOnClose struct {
	*transport.FakeConnection
	login transport.AuthorizationProvider
}

func (c *refreshingOnClose) Close() error {
	// Only the wait matters; the refresh fails once the provider ends.
	_, _ = c.login.Authorization(context.Background())
	return c.FakeConnection.Close()
}

func newRetryTestServer(t *testing.T) (*Server, *clock.Fake) {
	t.Helper()
	srv := newInternalTestServer(t)
	srv.cfg.DangerousAllowPrivateURLs = true
	fc := clock.NewFake()
	srv.clock = fc
	return srv, fc
}

func startRetrying(t *testing.T, srv *Server, fc *clock.Fake) *upstreamServer {
	t.Helper()
	srv.ConnectUpstreams([]config.ServerConfig{unavailableServer(t)})
	if err := fc.BlockUntilContext(t.Context(), 1); err != nil {
		t.Fatal("svc never backed off after its connect failed:", err)
	}
	return srv.upstreams.get("svc")
}

func unavailableServer(t *testing.T) config.ServerConfig {
	t.Helper()
	down := testutil.Serve(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	})
	return config.ServerConfig{Name: "svc", Transport: "http", URL: down.URL}
}
