//go:build test

package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
	"github.com/getfusi/mini/internal/configui"
	"github.com/getfusi/mini/internal/mcptest"
	"github.com/getfusi/mini/internal/transport"
)

type toolListConnection struct {
	*transport.FakeConnection
	name  string
	calls atomic.Int32
	list  func(context.Context, int32) (transport.ToolList, error)
}

func (c *toolListConnection) ListTools(ctx context.Context) (transport.ToolList, error) {
	return c.list(ctx, c.calls.Add(1))
}

func newToolListConnection(
	name string,
	list func(context.Context, int32) (transport.ToolList, error),
) *toolListConnection {
	return &toolListConnection{FakeConnection: &transport.FakeConnection{}, name: name, list: list}
}

func toolListNamed(name string, freshness transport.Freshness) transport.ToolList {
	return transport.ToolList{
		Tools:     []transport.ToolDefinition{{Name: name, InputSchema: json.RawMessage(`{}`)}},
		Freshness: freshness,
	}
}

func oldThenNew(fetch int32) string {
	if fetch == 1 {
		return "old"
	}
	return "new"
}

func newToolListTestServer(t *testing.T) (*Server, *clock.Fake) {
	t.Helper()
	s := newInternalTestServer(t)
	fc := clock.NewFake()
	s.clock = fc
	return s, fc
}

func addToolListConnection(t *testing.T, s *Server, c *toolListConnection) *upstreamServer {
	t.Helper()
	if err := s.AddConnection(t.Context(), config.ServerConfig{Name: c.name}, c); err != nil {
		t.Fatal(err)
	}
	u, err := s.getUpstream(c.name)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func readToolsList(s *Server) string {
	result, err := s.handleToolsList(context.Background(), nil)
	raw, _ := json.Marshal(result)
	return fmt.Sprint(string(raw), err)
}

func TestToolListExpiryRefetchesOnTheNextRead(t *testing.T) {
	s, fc := newToolListTestServer(t)
	c := newToolListConnection("svc", func(_ context.Context, n int32) (transport.ToolList, error) {
		return toolListNamed(oldThenNew(n), transport.FreshUntil(fc.Now().Add(time.Second))), nil
	})
	addToolListConnection(t, s, c)
	if got := readToolsList(s); !strings.Contains(got, "svc__old") || c.calls.Load() != 1 {
		t.Fatalf("read before expiry = %s after %d fetches; want the installed list", got, c.calls.Load())
	}
	fc.Advance(time.Second)
	if got := readToolsList(s); !strings.Contains(got, "svc__new") || strings.Contains(got, "svc__old") ||
		c.calls.Load() != 2 {
		t.Fatalf("read after expiry = %s after %d fetches; want one refetch", got, c.calls.Load())
	}
}

func TestToolListReadersShareOneRefreshPerUpstream(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, fc := newToolListTestServer(t)
		release := make(chan struct{})
		connections := make([]*toolListConnection, 0, 2)
		for _, name := range []string{"one", "two"} {
			c := newToolListConnection(name, func(ctx context.Context, n int32) (transport.ToolList, error) {
				if n > 1 {
					<-release
				}
				return toolListNamed(oldThenNew(n), transport.FreshUntil(fc.Now().Add(time.Second))), nil
			})
			addToolListConnection(t, s, c)
			connections = append(connections, c)
		}
		fc.Advance(time.Second)
		var wg sync.WaitGroup
		results := make([]string, 10)
		for i := range results {
			wg.Go(func() { results[i] = readToolsList(s) })
		}
		synctest.Wait()
		close(release)
		wg.Wait()
		for _, c := range connections {
			if c.calls.Load() != 2 {
				t.Fatalf("fetches = %d, want one shared refresh per upstream", c.calls.Load())
			}
		}
		for _, got := range results {
			if !strings.Contains(got, "one__new") || !strings.Contains(got, "two__new") {
				t.Fatalf("a reader got %s; want both refreshed lists", got)
			}
		}
	})
}

func TestToolListCancelledReaderLeavesTheSharedRefreshRunning(t *testing.T) {
	s, fc := newToolListTestServer(t)
	entered, release := make(chan struct{}), make(chan struct{})
	c := newToolListConnection("svc", func(ctx context.Context, n int32) (transport.ToolList, error) {
		if n == 2 {
			close(entered)
			select {
			case <-release:
			case <-ctx.Done():
				return transport.ToolList{}, ctx.Err()
			}
		}
		return toolListNamed(fmt.Sprint(n), transport.FreshUntil(fc.Now())), nil
	})
	u := addToolListConnection(t, s, c)
	done := u.refresher.refreshIfStale(fc.Now())
	<-entered
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.awaitCurrentToolLists(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled read = %v, want context.Canceled", err)
	}
	if other := u.refresher.refreshIfStale(fc.Now()); other != done {
		t.Fatal("a later reader did not join the refresh the cancelled reader left")
	}
	close(release)
	<-done
	if c.calls.Load() != 2 {
		t.Fatalf("fetches = %d, want the one shared refresh", c.calls.Load())
	}
}

func TestToolListDiscoveryReadsAnswerWithinTheWait(t *testing.T) {
	for _, tc := range []struct {
		name          string
		slowAnswer    time.Duration
		startupFirst  bool
		wantPublished bool
	}{
		{name: "hung upstreams"},
		{name: "slow upstreams publish after the read gives up", slowAnswer: discoveryWait + 15*time.Second, wantPublished: true},
		{name: "startup hold counts toward the wait", startupFirst: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				// The startup hold runs on the server clock, so these use the real one, which synctest
				// makes virtual.
				s := newInternalTestServer(t)
				for _, name := range []string{"one", "two"} {
					addToolListConnection(
						t,
						s,
						newToolListConnection(name, func(ctx context.Context, n int32) (transport.ToolList, error) {
							if n == 1 {
								return toolListNamed("old", transport.FreshUntil(time.Now())), nil
							}
							if tc.slowAnswer == 0 {
								<-ctx.Done()
								return transport.ToolList{}, ctx.Err()
							}
							time.Sleep(tc.slowAnswer)
							return toolListNamed("new", transport.FreshUntil(time.Now().Add(time.Hour))), nil
						}),
					)
				}
				if tc.startupFirst {
					s.startNeverConnecting(config.ServerConfig{Name: "connecting"})
				}
				started := time.Now()
				got := readToolsList(s)
				if elapsed := time.Since(started); elapsed != discoveryWait {
					t.Fatalf("read waited %v, want one request-wide %v", elapsed, discoveryWait)
				}
				if !strings.Contains(got, "one__old") || !strings.Contains(got, "two__old") {
					t.Fatalf("read that gave up = %s; want the lists it had", got)
				}
				if tc.startupFirst {
					s.remove("connecting", retireRemoved)
				}
				s.waitForUpstreamGoroutines()
				if got := readToolsList(s); tc.wantPublished != strings.Contains(got, "one__new") {
					t.Fatalf("read after the refresh ended = %s; want published=%v", got, tc.wantPublished)
				}
			})
		})
	}
}

func TestToolListShutdownReleasesDiscoveryReads(t *testing.T) {
	for name, shutdown := range map[string]func(*Server, *upstreamServer){
		"mini":     func(s *Server, _ *upstreamServer) { s.ReleaseShutdownHolds() },
		"upstream": func(_ *Server, u *upstreamServer) { u.beginStop() },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, fc := newToolListTestServer(t)
				u := addToolListConnection(
					t,
					s,
					newToolListConnection("svc", func(ctx context.Context, n int32) (transport.ToolList, error) {
						if n == 2 {
							<-ctx.Done()
							return transport.ToolList{}, ctx.Err()
						}
						return toolListNamed("old", transport.FreshUntil(fc.Now())), nil
					}),
				)
				read := make(chan string, 1)
				go func() { read <- readToolsList(s) }()
				synctest.Wait()
				started := time.Now()
				shutdown(s, u)
				if got := <-read; time.Since(started) != 0 || !strings.Contains(got, "svc__old") {
					t.Fatalf(
						"read during %s shutdown = %s after %v; want the list it had at once",
						name,
						got,
						time.Since(started),
					)
				}
				s.waitForUpstreamGoroutines()
			})
		})
	}
}

func TestToolListLateRefreshCannotPublishAfterLifecycleChange(t *testing.T) {
	for _, action := range []string{"remove", "replace", "reconnect"} {
		t.Run(action, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, fc := newToolListTestServer(t)
				release := make(chan struct{})
				c := newToolListConnection("svc", func(ctx context.Context, n int32) (transport.ToolList, error) {
					if n == 2 {
						select { // a stop cancels the refresh, which a real connection honors
						case <-release:
						case <-ctx.Done():
						}
					}
					return toolListNamed("late", transport.FreshUntil(fc.Now().Add(time.Hour))), nil
				})
				u := addToolListConnection(t, s, c)
				u.refresher.request()
				synctest.Wait()
				replacement := toolListNamed("replacement", transport.FreshUntil(fc.Now()))
				changeLifecycle(t, lifecycleChange{Server: s, Upstream: u, Action: action, Replacement: replacement})
				close(release)
				s.waitForUpstreamGoroutines()
				names := strings.Join(registeredToolNames(s), ",")
				if strings.Contains(names, "late") || (action != "remove" && !strings.Contains(names, "replacement")) {
					t.Fatalf("tools after a late refresh = %s; want only the replacement", names)
				}
				if action == "reconnect" && !u.refresher.freshness.Stale(fc.Now()) {
					t.Fatal("a late refresh made the reconnected list fresh")
				}
			})
		})
	}
}

type lifecycleChange struct {
	Server      *Server
	Upstream    *upstreamServer
	Action      string
	Replacement transport.ToolList
}

func changeLifecycle(t *testing.T, change lifecycleChange) {
	t.Helper()
	s, replacementConn := change.Server, &transport.FakeConnection{Tools: change.Replacement.Tools}
	switch change.Action {
	case "remove":
		if _, err := s.removeServerFromAgent("svc"); err != nil {
			t.Fatal(err)
		}
	case "replace":
		if err := s.AddConnection(t.Context(), config.ServerConfig{Name: "svc"}, replacementConn); err != nil {
			t.Fatal(err)
		}
	case "reconnect":
		s.adoptConn(change.Upstream, replacementConn, change.Replacement)
	}
}

func TestToolListRefreshKeepsAliasesAndPermissions(t *testing.T) {
	s, fc := newToolListTestServer(t)
	c := newToolListConnection("svc", func(context.Context, int32) (transport.ToolList, error) {
		return transport.ToolList{
			Tools: []transport.ToolDefinition{
				{Name: "enabled", InputSchema: json.RawMessage(`{}`)},
				{Name: "secret"},
			},
			Freshness: transport.FreshUntil(fc.Now()),
		}, nil
	})
	sc := config.ServerConfig{
		Name:        "svc",
		Projections: map[string]*config.ProjectionConfig{"enabled": {Alias: "alias"}},
		Permissions: &config.PermissionsConfig{Tools: map[string]config.Permission{"secret": "disabled"}},
	}
	if err := s.AddConnection(t.Context(), sc, c); err != nil {
		t.Fatal(err)
	}
	if got := readToolsList(s); !strings.Contains(got, "svc__alias") || strings.Contains(got, "secret") {
		t.Fatalf("refreshed tools/list = %s; want the alias and no disabled tool", got)
	}
	if _, err := s.reg.Lookup("svc.alias"); err != nil {
		t.Fatalf("refreshed alias lookup: %v", err)
	}
}

func TestReapplyAliases_duringARefreshPublish_doesNotRace(t *testing.T) {
	s, _ := newToolListTestServer(t)
	conn := &transport.FakeConnection{}
	if err := s.AddConnection(t.Context(), config.ServerConfig{Name: "svc"}, conn); err != nil {
		t.Fatal(err)
	}
	u := s.upstreams.get("svc")
	var wg sync.WaitGroup

	wg.Go(func() {
		for range 100 {
			s.publishRefreshedTools(u, conn, toolListNamed("refreshed", transport.Freshness{}))
		}
	})
	wg.Go(func() {
		for range 100 {
			s.republishServerTools("svc")
		}
	})

	wg.Wait() // the race detector fails the test on an unsynchronized read of the tool list
}

func TestToolsOnAPageThatFailedToRefreshStayDisabled(t *testing.T) {
	s := newInternalTestServer(t)
	sc := config.ServerConfig{
		Name: "svc", Transport: "http", URL: upstreamFailingSecondPage(t, 2).URL,
		Permissions: &config.PermissionsConfig{NewTools: config.PermissionDisabled},
	}
	configtest.WriteServer(t, s.configDir, sc)
	if err := s.AddUpstream(t.Context(), sc); err != nil {
		t.Fatal(err)
	}
	u := s.upstreams.get("svc")
	u.refresher.request()
	s.waitForUpstreamGoroutines()

	_, err := configPageBackend{s}.ApplyPermissions("svc", configui.ApplyRequest{
		Loaded: sc.Permissions, NewTools: config.PermissionEnabled,
	})
	if err != nil {
		t.Fatal(err)
	}
	u.refresher.request()
	s.waitForUpstreamGoroutines()

	if !u.offers("second") {
		t.Fatal("the refresh that worked didn't bring back the second page")
	}
	if _, err := s.lookupTool("svc", "second"); err == nil {
		t.Error("enabling new tools turned on a tool the server already had")
	}
}

func upstreamFailingSecondPage(t *testing.T, failingListing int32) *mcptest.Server {
	var requests atomic.Int32
	return mcptest.NewHTTP(t, mcptest.Upstream{
		Methods: map[string]mcptest.Method{"tools/list": func(mcptest.Request) mcptest.Reply {
			n := requests.Add(1)
			switch {
			case n%2 == 1:
				return mcptest.Reply{
					Result: map[string]any{"tools": []mcptest.Tool{{Name: "first"}}, "nextCursor": "2"},
				}
			case n == 2*failingListing:
				return mcptest.Reply{Error: &mcptest.Error{Code: -32603, Message: "database is down"}}
			}
			return mcptest.Reply{Result: map[string]any{"tools": []mcptest.Tool{{Name: "second"}}}}
		}},
	})
}

func TestAListThatRepeatsACursorIsFetchedOncePerRead(t *testing.T) {
	s := newInternalTestServer(t)
	var pagingWorks atomic.Bool
	upstream := mcptest.NewHTTP(t, mcptest.Upstream{
		Methods: map[string]mcptest.Method{"tools/list": func(mcptest.Request) mcptest.Reply {
			if pagingWorks.Load() {
				return mcptest.Reply{Result: map[string]any{"tools": []mcptest.Tool{{Name: "first"}, {Name: "second"}}}}
			}
			return mcptest.Reply{Result: map[string]any{"tools": []mcptest.Tool{{Name: "first"}}, "nextCursor": "2"}}
		}},
	})
	if err := s.AddUpstream(
		t.Context(),
		config.ServerConfig{Name: "svc", Transport: "http", URL: upstream.URL},
	); err != nil {
		t.Fatal(err)
	}
	agent := readyAgentStream(s)

	const pagesPerFetch = 2
	for reads := 1; reads <= 3; reads++ {
		if got := readToolsList(s); !strings.Contains(got, "svc__first") {
			t.Fatalf("tools/list = %s, want the tools the server gave", got)
		}
		s.waitForUpstreamGoroutines()
		if got, want := upstream.Count("tools/list"), pagesPerFetch*(1+reads); got != want {
			t.Fatalf("after %d reads the server got %d page requests, want %d: one fetch per read", reads, got, want)
		}
	}
	if got := receiveCount(agent); got != 0 {
		t.Errorf("fetching the same list again told agents %d times that it changed, want none", got)
	}
	pagingWorks.Store(true)
	if got := readToolsList(s); !strings.Contains(got, "svc__second") {
		t.Errorf("tools/list once paging works = %s, want the tool that was missing", got)
	}
}

func TestStartup_aFailedToolsPageIsReportedAndRetried(t *testing.T) {
	s, fc := newToolListTestServer(t)
	s.start(config.ServerConfig{Name: "svc", Transport: "http", URL: upstreamFailingSecondPage(t, 1).URL})

	failed := waitForPageView(t, s, func(v configui.ServerView) bool { return v.LastError != "" })
	if want := "list tools from svc: couldn't get the full tool list: page 2: "; failed.State != configui.StateConnecting ||
		!strings.HasPrefix(failed.LastError, want) ||
		!strings.Contains(failed.LastError, "database is down") {
		t.Errorf("after page 2 failed: %+v; want connecting, with an error starting %q", failed, want)
	}
	if err := fc.BlockUntilContext(t.Context(), 1); err != nil {
		t.Fatal(err)
	}
	fc.Advance(time.Second)
	s.WaitForOpenLoops()

	if got := registeredToolNames(s); !slices.Equal(got, []string{"svc.first", "svc.second"}) {
		t.Errorf("tools after the retry = %v, want both pages", got)
	}
}
