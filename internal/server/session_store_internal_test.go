//go:build test

package server

import (
	"context"
	"io"
	"log/slog"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/testutil"
	"github.com/getfusi/mini/internal/transport"
)

func TestSessionStore_evictIdle_removesSession(t *testing.T) {
	fakeClock := clock.NewFake()
	st := newSessionStore(fakeClock)
	st.getOrCreate("abcdefghijklmnop")
	fakeClock.Advance(2 * time.Hour)
	st.evictIdle(fakeClock.Now().Add(-time.Hour))

	if st.count() != 0 {
		t.Errorf("expected 0 sessions after eviction, got %d", st.count())
	}
}

func TestSessionStore_evictIdle_keepsActiveSession(t *testing.T) {
	fakeClock := clock.NewFake()
	st := newSessionStore(fakeClock)
	st.getOrCreate("abcdefghijklmnop")
	st.evictIdle(fakeClock.Now().Add(-time.Hour))

	if st.count() != 1 {
		t.Errorf("expected 1 session (recently used), got %d", st.count())
	}
}

func TestSessionStore_evictIdle_keepsInFlightRequest(t *testing.T) {
	fakeClock := clock.NewFake()
	st := newSessionStore(fakeClock)
	s, release := st.acquire("abcdefghijklmnop")
	fakeClock.Advance(2 * time.Hour)
	st.evictIdle(fakeClock.Now().Add(-time.Hour))
	if got := st.getOrCreate("abcdefghijklmnop"); got != s {
		t.Fatal("in-flight session was evicted")
	}
	release()
	fakeClock.Advance(2 * time.Hour)
	st.evictIdle(fakeClock.Now().Add(-time.Hour))
	if got := st.getOrCreate("abcdefghijklmnop"); got == s {
		t.Fatal("completed idle session was not evicted")
	}
}

func TestSessionStore_getOrCreate_returnsSameSession(t *testing.T) {
	st := newSessionStore(clock.NewFake())
	s1 := st.getOrCreate("abcdefghijklmnop")
	s2 := st.getOrCreate("abcdefghijklmnop")
	if s1 != s2 {
		t.Error("expected same session for same ID")
	}
}

func TestSessionStore_getOrCreate_separateSessions(t *testing.T) {
	st := newSessionStore(clock.NewFake())
	s1 := st.getOrCreate("aaaaaaaaaaaaaaaa")
	s2 := st.getOrCreate("bbbbbbbbbbbbbbbb")
	if s1 == s2 {
		t.Error("expected distinct sessions for distinct IDs")
	}
	if st.count() != 2 {
		t.Errorf("expected 2 sessions, got %d", st.count())
	}
}

func TestSessionStore_evictIdle_removesOldSessions(t *testing.T) {
	fakeClock := clock.NewFake()
	st := newSessionStore(fakeClock)
	st.getOrCreate("old")
	fakeClock.Advance(2 * time.Hour)
	st.getOrCreate("fresh")

	st.evictIdle(fakeClock.Now().Add(-time.Hour))

	if st.count() != 1 {
		t.Errorf("expected 1 session after eviction, got %d", st.count())
	}
}

func TestSessionStore_evictIdle_closesEvictedConns(t *testing.T) {
	fakeClock := clock.NewFake()
	st := newSessionStore(fakeClock)
	s := st.getOrCreate("stale")
	fake := &transport.FakeConnection{}
	s.SetConn(upstreamNamed("srv"), fake)
	fakeClock.Advance(2 * time.Hour)

	st.evictIdle(fakeClock.Now().Add(-time.Hour))

	if !fake.Closed {
		t.Error("expected evicted session's connections to be closed")
	}
}

func TestSessionStore_evictIdle_keepsActiveNotificationSession(t *testing.T) {
	fakeClock := clock.NewFake()
	st := newSessionStore(fakeClock)
	s := st.getOrCreate("stdio")
	ch, ok := s.openToolsChangedStream()
	if !ok {
		t.Fatal("expected notification stream to open")
	}
	defer s.closeToolsChangedStream(ch)
	fakeClock.Advance(2 * time.Hour)

	st.evictIdle(fakeClock.Now().Add(-time.Hour))

	if st.count() != 1 {
		t.Fatalf("expected active stdio session to be preserved, got %d sessions", st.count())
	}
}

func TestSessionStore_evictIdle_unblocksPendingWaiters(t *testing.T) {
	fakeClock := clock.NewFake()
	st := newSessionStore(fakeClock)
	s := st.getOrCreate("stale")
	fakeClock.Advance(2 * time.Hour)

	unblocked := make(chan bool, 1)
	go func() {
		unblocked <- s.waitInitialized(context.Background())
	}()

	st.evictIdle(fakeClock.Now().Add(-time.Hour))

	if testutil.WaitForReceive(t, unblocked, "waitInitialized to return after session eviction") {
		t.Error("waitInitialized should return false for evicted session")
	}
}

func TestRunSessionEviction_evictsIdleSessions(t *testing.T) {
	fakeClock := clock.NewFake()
	cfg := config.DefaultConfig()
	cfg.ResponseDir = t.TempDir()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := New(Params{Config: cfg, ConfigDir: t.TempDir(), Logger: logger, Clock: fakeClock})

	srv.sessions.getOrCreate("old-session")
	fakeClock.Advance(2 * time.Hour)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	evicted := make(chan struct{}, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		srv.runSessionEviction(ctx, time.Hour, func() { evicted <- struct{}{} })
	}()

	if err := fakeClock.BlockUntilContext(context.Background(), 2); err != nil {
		t.Fatal("ticker not registered:", err)
	}
	fakeClock.Advance(30 * time.Minute)

	testutil.WaitForReceive(t, evicted, "the eviction to complete")
	cancel()
	<-done
	if got := srv.sessions.count(); got != 0 {
		t.Errorf("expected 0 sessions after eviction, got %d", got)
	}
}

func TestSessionIDPrefixKeepsFullIDsOutOfLogs(t *testing.T) {
	if got := sessionIDPrefix("abcdefghijklmnop"); got != "abcdefgh" {
		t.Fatalf("prefix = %q, want the first 8 characters", got)
	}
	if got := sessionIDPrefix("short"); got != "short" {
		t.Fatalf("prefix of a short id = %q", got)
	}
}

func TestSessionStore_get_doesNotCreate(t *testing.T) {
	st := newSessionStore(clock.NewFake())
	if s := st.get("missing"); s != nil || st.count() != 0 {
		t.Fatalf("get created a session: %v, count %d", s, st.count())
	}
	created := st.getOrCreate("present")
	if st.get("present") != created {
		t.Fatal("get did not return the stored session")
	}
}

func TestSessionStore_delete_closesTheSession(t *testing.T) {
	st := newSessionStore(clock.NewFake())
	conn := &transport.FakeConnection{}
	st.getOrCreate("gone").SetConn(upstreamNamed("srv"), conn)
	st.delete("gone")
	st.delete("never-existed")
	if !conn.Closed || st.get("gone") != nil {
		t.Fatalf("after delete: conn closed=%v, session kept=%v", conn.Closed, st.get("gone") != nil)
	}
}

func TestSessionStore_closeAll_closesAndForgetsEverySession(t *testing.T) {
	st := newSessionStore(clock.NewFake())
	first, second := &transport.FakeConnection{}, &transport.FakeConnection{}
	st.getOrCreate("a").SetConn(upstreamNamed("srv"), first)
	st.getOrCreate("b").SetConn(upstreamNamed("srv"), second)
	st.closeAll()
	if !first.Closed || !second.Closed || st.count() != 0 {
		t.Fatalf("closed = %v/%v, sessions left = %d", first.Closed, second.Closed, st.count())
	}
}

func TestStop_whenServersAreSlowToExit_closesThemTogether(t *testing.T) {
	for name, stop := range map[string]func(t *testing.T, first, second transport.Connection){
		"mini stops": func(t *testing.T, first, second transport.Connection) {
			srv := newInternalTestServer(t)
			for name, conn := range map[string]transport.Connection{"one": first, "two": second} {
				if err := srv.AddConnection(t.Context(), config.ServerConfig{Name: name}, conn); err != nil {
					t.Error(err)
				}
			}
			srv.Close()
		},
		"mini stops with shared and chat servers": func(t *testing.T, first, second transport.Connection) {
			srv := newInternalTestServer(t)
			if err := srv.AddConnection(t.Context(), config.ServerConfig{Name: "shared"}, first); err != nil {
				t.Error(err)
			}
			srv.sessions.getOrCreate("chat").SetConn(upstreamNamed("private"), second)
			srv.Close()
		},
		"mini stops with several chats": func(_ *testing.T, first, second transport.Connection) {
			sessionsUsing(upstreamNamed("svc"), first, second).closeAll()
		},
		"a server used by several chats is retired": func(_ *testing.T, first, second transport.Connection) {
			retired := upstreamNamed("svc")
			sessionsUsing(retired, first, second).closeServerConnections(retired)
		},
		"idle chats expire": func(_ *testing.T, first, second transport.Connection) {
			st := sessionsUsing(upstreamNamed("svc"), first, second)
			st.evictIdle(st.clock.Now().Add(time.Hour))
		},
		"a chat with several servers ends": func(_ *testing.T, first, second transport.Connection) {
			session := newSession(clock.NewFake())
			session.SetConn(upstreamNamed("one"), first)
			session.SetConn(upstreamNamed("two"), second)
			session.Close()
		},
	} {
		t.Run(name, func(t *testing.T) {
			bothClosing := &sync.WaitGroup{}
			bothClosing.Add(2)
			stopped := testutil.RunInBackground(func() error {
				stop(t, &exitsWithTheOthers{closing: bothClosing}, &exitsWithTheOthers{closing: bothClosing})
				return nil
			})
			testutil.WaitForReceive(t, stopped, "both servers to be closing at the same time")
		})
	}
}

func sessionsUsing(upstream *upstreamServer, conns ...transport.Connection) *sessionStore {
	st := newSessionStore(clock.NewFake())
	for i, conn := range conns {
		st.getOrCreate(strconv.Itoa(i)).SetConn(upstream, conn)
	}
	return st
}

// exitsWithTheOthers is a server whose Close returns only once every server sharing closing is being closed.
type exitsWithTheOthers struct {
	transport.FakeConnection
	closing *sync.WaitGroup
}

func (c *exitsWithTheOthers) Close() error {
	c.closing.Done()
	c.closing.Wait()
	return c.FakeConnection.Close()
}

func TestSessionStore_closeServerConnections_onlyClosesTheRetiredServer(t *testing.T) {
	st := newSessionStore(clock.NewFake())
	retired, replacement, other := upstreamNamed("svc"), upstreamNamed("svc"), upstreamNamed("other")
	retiredConn, replacementConn, otherConn := &transport.FakeConnection{}, &transport.FakeConnection{}, &transport.FakeConnection{}
	session := st.getOrCreate("a")
	session.SetConn(retired, retiredConn)
	session.SetConn(replacement, replacementConn)
	session.SetConn(other, otherConn)
	otherSession := st.getOrCreate("b")
	otherSessionConn := &transport.FakeConnection{}
	otherSession.SetConn(retired, otherSessionConn)

	st.closeServerConnections(retired)

	if !retiredConn.Closed || !otherSessionConn.Closed || session.Conn(retired) != nil ||
		otherSession.Conn(retired) != nil {
		t.Fatal("a retired server's per-session connection survived")
	}
	if replacementConn.Closed || session.Conn(replacement) != replacementConn {
		t.Fatal("the replacement's per-session connection, which has the same name, was closed")
	}
	if otherConn.Closed || session.Conn(other) != otherConn {
		t.Fatal("another server's per-session connection was closed")
	}
}

func TestSessionStore_closeServerConnections_forgetsTheRetiredServersDialLock(t *testing.T) {
	st := newSessionStore(clock.NewFake())
	retired := upstreamNamed("svc")
	session := st.getOrCreate("a")
	unlock, err := session.lockDial(t.Context(), retired)
	if err != nil {
		t.Fatal(err)
	}
	unlock()

	st.closeServerConnections(retired)

	session.dialLocksMu.Lock()
	_, kept := session.dialLocks[retired]
	session.dialLocksMu.Unlock()
	if kept {
		t.Fatal("the session kept the retired server's dial lock")
	}
}

func TestSessionStore_aggregateMetrics(t *testing.T) {
	st := newSessionStore(clock.NewFake())
	a, b := st.getOrCreate("a"), st.getOrCreate("b")
	if got := st.aggregateMetrics(); got["active"] != 2 || got["avg_latency_ms"] != nil {
		t.Fatalf("metrics before any call = %v, want two active sessions and no average", got)
	}
	a.totalCalls.Store(1)
	a.totalErrors.Store(1)
	a.totalLatencyMs.Store(100)
	a.estTokensSaved.Store(5)
	b.totalCalls.Store(3)
	b.totalErrors.Store(1)
	b.totalLatencyMs.Store(300)
	b.estTokensSaved.Store(7)
	got := st.aggregateMetrics()
	want := map[string]any{
		"active": 2, "calls": int64(4), "errors": int64(2), "est_tokens_saved": int64(12), "avg_latency_ms": int64(100),
	}
	if len(got) != len(want) {
		t.Fatalf("metrics = %v, want %v", got, want)
	}
	for key, value := range want {
		if got[key] != value {
			t.Fatalf("metrics[%q] = %v, want %v (all: %v)", key, got[key], value, got)
		}
	}
}
