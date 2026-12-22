//go:build test

package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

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

func TestProxyCall_whenTheServerIsReplacedMidCall_reachesNeitherServer(t *testing.T) {
	for _, tc := range []struct {
		name     string
		mode     config.SessionMode
		clockUse int // which reading of the clock the replacement happens at
	}{
		{"shared, while the tool is looked up", config.SessionModeShared, 1},
		{"per_session, while the tool is looked up", config.SessionModePerSession, 1},
		{"shared, after the tool is looked up", config.SessionModeShared, 2},
		{"per_session, after the tool is looked up", config.SessionModePerSession, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := newInternalTestServer(t)
			hooked := &hookedClock{Clock: srv.clock}
			srv.clock = hooked
			start := func() *transport.FakeConnection {
				conn := &transport.FakeConnection{
					Tools:     []transport.ToolDefinition{{Name: "delete"}},
					Responses: map[string]json.RawMessage{"tools/call": pingOKResult},
				}
				srv.startWith(
					config.ServerConfig{Name: "svc", SessionMode: tc.mode},
					func(context.Context, config.ServerConfig) (transport.Connection, transport.ToolList, error) {
						return conn, transport.ToolList{Tools: conn.Tools}, nil
					},
				)
				srv.WaitForOpenLoops()
				return conn
			}
			old := start()
			session := newSession(srv.clock)
			defer session.Close()
			var replacement *transport.FakeConnection
			hooked.onUse(tc.clockUse, func() { replacement = start() })

			result, err := srv.handleProxyCall(t.Context(), toolCallRequest{Name: "svc__delete"}, session)
			if err != nil {
				t.Fatal(err)
			}

			if replacement == nil {
				t.Fatal("setup: the server was not replaced during the call")
			}
			if old.LastParams != nil || replacement.LastParams != nil {
				t.Errorf("old server got the call: %v, replacement got it: %v; want neither",
					old.LastParams != nil, replacement.LastParams != nil)
			}
			if text, _ := json.Marshal(result); !strings.Contains(string(text), "try again") {
				t.Errorf("result = %s, want it to tell the agent to try again", text)
			}
		})
	}
}

// hookedClock runs a function at a chosen reading of the time, to stop a call at a known point.
type hookedClock struct {
	clock.Clock
	mu   sync.Mutex
	left int
	hook func()
}

func (c *hookedClock) onUse(n int, hook func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.left, c.hook = n, hook
}

func (c *hookedClock) Now() time.Time {
	c.mu.Lock()
	c.left--
	due := c.left == 0
	c.mu.Unlock()
	if due {
		c.hook()
	}
	return c.Clock.Now()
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

func TestAddConnection_readsLiveAliasesWhileAConfigEditWritesThem(t *testing.T) {
	srv := newInternalTestServer(t)
	srv.projections.setServer("svc", map[string]*config.ProjectionConfig{"getData": {Alias: "fetch"}})
	tools := []transport.ToolDefinition{{Name: "getData", InputSchema: json.RawMessage(`{}`)}}
	var wg sync.WaitGroup
	wg.Go(func() {
		for i := range 100 {
			srv.projections.setServer("svc", map[string]*config.ProjectionConfig{
				"getData": {Alias: fmt.Sprintf("fetch%d", i)},
			})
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
		srv.projections.setServer("svc", aliased)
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
