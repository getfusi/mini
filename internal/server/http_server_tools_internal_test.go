//go:build test

package server

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/daemon"
	"github.com/getfusi/mini/internal/testutil"
	"github.com/getfusi/mini/internal/transport"
)

func TestCLIListing_doesNotStartAFolderProcess(t *testing.T) {
	f := newCLIFixture(t)
	f.failOnStart(t)
	if w := f.post(t.Context(), daemon.ServerToolsPath); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
}

func TestCLIListing_afterItsListExpires_asksTheServerAgain(t *testing.T) {
	s, fc := newToolListTestServer(t)
	c := newToolListConnection("svc", func(_ context.Context, n int32) (transport.ToolList, error) {
		return toolListNamed(oldThenNew(n), transport.FreshUntil(fc.Now().Add(time.Second))), nil
	})
	addToolListConnection(t, s, c)
	u := s.upstreams.get("svc")
	hash, err := u.savedSettings().ConnectionHash(false)
	if err != nil {
		t.Fatal(err)
	}
	f := cliFixture{
		srv: s, u: u,
		req: daemon.ServerToolRequest{Server: "svc", SettingsHash: hash}, folder: t.TempDir(),
	}
	fc.Advance(time.Second)

	w := f.post(t.Context(), daemon.ServerToolsPath)

	if got := w.Body.String(); w.Code != 200 || !strings.Contains(got, `"new"`) || strings.Contains(got, `"old"`) {
		t.Fatalf("listing after expiry = %d %s, want only the server's new tool", w.Code, got)
	}
}

func TestCLICalls_startOnce(t *testing.T) { synctest.Test(t, cliStartsOnce) }

func cliStartsOnce(t *testing.T) {
	f := newCLIFixture(t)
	entered, release := make(chan struct{}), make(chan struct{})
	var starts atomic.Int32
	f.u.open = heldCLIStart(entered, release, &starts)
	f.req.StartServer = true
	first := f.backgroundPrepare(t)
	testutil.WaitForReceive(t, entered, "folder startup")
	second := f.backgroundPrepare(t)
	synctest.Wait()
	close(release)
	for _, done := range []<-chan error{first, second} {
		if code := testutil.WaitForReceive(t, done, "preparation"); code != nil {
			t.Fatal(code)
		}
	}
	if starts.Load() != 1 {
		t.Fatal("duplicate starts", starts.Load())
	}
}

func TestCLIStartupFailure_neverFallsBack(t *testing.T) {
	f := newCLIFixture(t)
	f.req.StartServer = true
	w := f.post(t.Context(), daemon.ServerToolsPath)
	if w.Code != 422 || !strings.Contains(w.Body.String(), "start failed") || f.u.calls.Load() != 0 {
		t.Fatalf("prepare = %d %s", w.Code, w.Body)
	}
}

func (f cliFixture) backgroundPrepare(t *testing.T) <-chan error {
	t.Helper()
	return testutil.RunInBackground(func() error {
		w := f.post(t.Context(), daemon.ServerToolsPath)
		if w.Code != 200 {
			return errors.New(w.Body.String())
		}
		return nil
	})
}

func heldCLIStart(entered, release chan struct{}, starts *atomic.Int32) openFunc {
	return func(ctx context.Context, _ config.ServerConfig, _ string) (transport.Connection, transport.ToolList, error) {
		starts.Add(1)
		close(entered)
		select {
		case <-release:
			return answeringConn(), transport.ToolList{}, nil
		case <-ctx.Done():
			return nil, transport.ToolList{}, ctx.Err()
		}
	}
}

func TestCLIPreparation_replacesAndClosesDeadFolderConnection(t *testing.T) {
	f := newCLIFixture(t)
	owner, end := f.srv.acquireFolder(f.folder)
	defer end()
	dead := &closedCLIConn{}
	owner.SetConn(f.u, dead)
	f.u.open = func(context.Context, config.ServerConfig, string) (transport.Connection, transport.ToolList, error) {
		return answeringConn(), transport.ToolList{}, nil
	}
	f.prepare(t)
	if !dead.Closed || owner.Conn(f.u) == dead {
		t.Fatal("dead process wasn't discarded and closed")
	}
	if w := f.call(t); w.Code != 200 || f.u.calls.Load() != 1 {
		t.Fatalf("call=%d; dispatches=%d", w.Code, f.u.calls.Load())
	}
}

func TestCLIPreparation_aStartThatNeverEndsStopsAtTheTimeLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newCLIFixtureFor(t, config.ServerConfig{
			Name: "svc", Command: "svc", HandshakeTimeout: "0", ToolTimeout: "7s",
		})
		f.u.open = heldCLIStart(make(chan struct{}), nil, new(atomic.Int32))
		f.req.StartServer = true
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		w := f.post(ctx, daemon.ServerToolsPath)
		if w.Code != 422 || !strings.Contains(w.Body.String(), "svc didn't start within tool_timeout (7s)") {
			t.Fatalf("prepare = %d %s, want it stopped by tool_timeout", w.Code, w.Body)
		}
	})
}

func TestCLIPreparation_declinesAPerSessionServer(t *testing.T) {
	f := newCLIFixtureFor(t, config.ServerConfig{
		Name: "svc", Command: "svc", SessionMode: config.SessionModePerSession,
	})
	if w := f.post(t.Context(), daemon.ServerToolsPath); w.Code != 409 {
		t.Fatalf("prepare = %d, want 409: a terminal has no session to run the server in", w.Code)
	}
}

func TestCLIPreparation_aFolderMiniMayNotOpenDeclinesOnlyServersThatRunInIt(t *testing.T) {
	folder := forbiddenFolder(t)
	for name, tc := range map[string]struct {
		server config.ServerConfig
		want   int
	}{
		"one process per folder": {config.ServerConfig{Name: "svc", Command: "svc"}, 409},
		"shared": {
			config.ServerConfig{Name: "svc", Command: "svc", SessionMode: config.SessionModeShared}, 200,
		},
		"one copy per computer": {config.ServerConfig{Name: "svc", Command: "chrome-devtools-mcp"}, 200},
	} {
		t.Run(name, func(t *testing.T) {
			f := newCLIFixtureFor(t, tc.server)
			f.failOnStart(t)
			f.folder, f.req.StartServer = folder, true
			if w := f.post(t.Context(), daemon.ServerToolsPath); w.Code != tc.want {
				t.Fatalf("prepare = %d %s, want %d", w.Code, w.Body, tc.want)
			}
		})
	}
}

func (f cliFixture) startFirstConnect() {
	f.u.mu.Lock()
	defer f.u.mu.Unlock()
	f.u.conn, f.u.ready, f.u.openLoopRunning = nil, false, true
	f.u.holdStartedAt = f.srv.clock.Now()
}

func TestCLIPreparation_declinesAtOnceWhenTheConnectingServerHasOtherSettings(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newCLIFixture(t)
		f.startFirstConnect()
		f.req.SettingsHash = "edited"
		start := time.Now()
		if w := f.post(t.Context(), daemon.ServerToolsPath); w.Code != 409 || time.Since(start) != 0 {
			t.Fatalf("prepare = %d after %s, want 409 without waiting", w.Code, time.Since(start))
		}
	})
}

func TestCLIPreparation_declinesAsSoonAsTheConnectingServerIsRemoved(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newCLIFixture(t)
		f.startFirstConnect()
		start := time.Now()
		prepared := f.backgroundPrepare(t)
		synctest.Wait()
		f.srv.remove("svc", retireRemoved)
		if err := testutil.WaitForReceive(t, prepared, "the declined request"); err == nil || time.Since(start) != 0 {
			t.Fatalf("prepare = %v after %s, want it declined on removal", err, time.Since(start))
		}
	})
}

func TestCLIPreparation_waitsUntilTheFirstConnectHasFinished(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newCLIFixture(t)
		f.startFirstConnect()
		prepared := f.backgroundPrepare(t)
		synctest.Wait()
		f.srv.adoptConn(f.u, answeringConn(), transport.ToolList{})
		synctest.Wait()
		f.srv.endOpenLoop(f.u)
		if err := testutil.WaitForReceive(t, prepared, "the prepared request"); err != nil {
			t.Fatalf("prepare = %v, want it to use the server that just connected", err)
		}
	})
}
