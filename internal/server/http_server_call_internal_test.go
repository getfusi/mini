//go:build test

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/daemon"
	"github.com/getfusi/mini/internal/testutil"
	"github.com/getfusi/mini/internal/transport"
)

type terminalFixture struct {
	srv    *Server
	u      *upstreamServer
	req    daemon.ServerRequest
	folder string
}

func newTerminalFixture(t *testing.T) terminalFixture {
	t.Helper()
	s := newInternalTestServer(t)
	sc := config.ServerConfig{Name: "svc", Command: "svc"}
	if err := s.AddConnection(t.Context(), sc, answeringConn()); err != nil {
		t.Fatal(err)
	}
	hash, err := sc.ConnectionHash(false)
	if err != nil {
		t.Fatal(err)
	}
	return terminalFixture{
		srv: s, u: s.upstreams.get("svc"),
		req: daemon.ServerRequest{Server: "svc", Settings: hash}, folder: t.TempDir(),
	}
}

func (f terminalFixture) post(ctx context.Context, path string) *httptest.ResponseRecorder {
	raw, _ := json.Marshal(f.req)
	r := httptest.NewRequest(http.MethodPost, "http://localhost"+path, bytes.NewReader(raw)).WithContext(ctx)
	r.Header.Set(daemon.FolderHeader, url.PathEscape(f.folder))
	w := httptest.NewRecorder()
	f.srv.ServeHTTP(w, r)
	return w
}

func (f terminalFixture) prepare(t *testing.T) {
	t.Helper()
	f.req.Prepare = true
	if w := f.post(t.Context(), daemon.ServerToolsPath); w.Code != 200 {
		t.Fatalf("prepare = %d: %s", w.Code, w.Body)
	}
}

func (f terminalFixture) call(t *testing.T) *httptest.ResponseRecorder {
	t.Helper()
	f.req.Call = &transport.ToolCallParams{
		Name:      "ping",
		Arguments: map[string]any{"id": json.Number("9007199254740993")},
	}
	return f.post(t.Context(), daemon.ServerCallPath)
}

func TestTerminalListing_doesNotStartAndCallDoesNotDial(t *testing.T) {
	f := newTerminalFixture(t)
	f.u.open = func(context.Context, config.ServerConfig, string) (transport.Connection, transport.ToolList, error) {
		t.Error("unexpected start")
		return nil, transport.ToolList{}, errors.New("start")
	}
	if w := f.post(t.Context(), daemon.ServerToolsPath); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	if w := f.call(t); w.Code != 409 || f.u.calls.Load() != 0 {
		t.Fatalf("call = %d, dispatches=%d", w.Code, f.u.calls.Load())
	}
	f.folder = ""
	f.u.mu.Lock()
	f.u.saved.Command = "changed"
	f.u.mu.Unlock()
	if w := f.call(t); w.Code != 409 || f.u.calls.Load() != 0 {
		t.Fatalf("changed call = %d, dispatches=%d", w.Code, f.u.calls.Load())
	}
}

func TestTerminalListing_afterItsListExpires_asksTheServerAgain(t *testing.T) {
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
	f := terminalFixture{
		srv: s, u: u,
		req: daemon.ServerRequest{Server: "svc", Settings: hash}, folder: t.TempDir(),
	}
	fc.Advance(time.Second)

	w := f.post(t.Context(), daemon.ServerToolsPath)

	if got := w.Body.String(); w.Code != 200 || !strings.Contains(got, `"new"`) || strings.Contains(got, `"old"`) {
		t.Fatalf("listing after expiry = %d %s, want only the server's new tool", w.Code, got)
	}
}

func TestTerminalCalls_startOnce(t *testing.T) { synctest.Test(t, terminalStartsOnce) }

func terminalStartsOnce(t *testing.T) {
	f := newTerminalFixture(t)
	entered, release := make(chan struct{}), make(chan struct{})
	var starts atomic.Int32
	f.u.open = heldTerminalStart(entered, release, &starts)
	f.req.Prepare = true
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

func TestTerminalCall_keepsFolderAliveUntilFiveMinutesAfterCancellation(t *testing.T) {
	f := newTerminalFixture(t)
	fc := clock.NewFake()
	f.srv.clock = fc
	f.srv.folders = newSessionStore(fc)
	c := &callUntilCancelled{FakeConnection: answeringConn(), entered: make(chan struct{})}
	owner, end := f.srv.acquireFolder(f.folder)
	owner.SetConn(f.u, c)
	end()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	f.req.Call = &transport.ToolCallParams{Name: "ping"}
	done := f.backgroundCall(ctx)
	testutil.WaitForReceive(t, c.entered, "terminal dispatch")
	fc.Advance(time.Hour)
	f.srv.closeUnusedServers()
	if c.Closed {
		t.Fatal("closed active call")
	}
	cancel()
	if err := testutil.WaitForReceive(t, done, "cancelled request"); err != nil {
		t.Fatal(err)
	}
	f.checkIdleCompletion(t, fc, c)
}

func (f terminalFixture) checkIdleCompletion(t *testing.T, fc *clock.Fake, c *callUntilCancelled) {
	t.Helper()
	fc.Advance(5 * time.Minute)
	f.srv.closeUnusedServers()
	if c.Closed {
		t.Fatal("closed before idle limit")
	}
	fc.Advance(time.Minute)
	f.srv.closeUnusedServers()
	if !c.Closed {
		t.Fatal("idle folder retained")
	}
}

func TestTerminalStartupFailure_neverFallsBack(t *testing.T) {
	f := newTerminalFixture(t)
	f.u.open = func(context.Context, config.ServerConfig, string) (transport.Connection, transport.ToolList, error) {
		return nil, transport.ToolList{}, errors.New("start failed; fix the command")
	}
	f.req.Prepare = true
	w := f.post(t.Context(), daemon.ServerToolsPath)
	if w.Code != 422 || !strings.Contains(w.Body.String(), "start failed") || f.u.calls.Load() != 0 {
		t.Fatalf("prepare = %d %s", w.Code, w.Body)
	}
}

func TestTerminalCall_returnsRawToolErrorsAndRPCFailures(t *testing.T) {
	for i, tc := range []terminalAnswer{
		{raw: `{"content":[],"isError":true}`, code: 200},
		{err: &transport.RPCError{Code: -32602, Message: "unknown tool"}, code: 422},
		{err: &transport.ConnectionError{Err: errors.New("lost")}, code: 422, uncertain: true},
		{err: io.ErrUnexpectedEOF, code: 422},
	} {
		t.Run(fmt.Sprint(i), func(t *testing.T) { checkTerminalAnswer(t, tc) })
	}
}

type terminalAnswer struct {
	raw       string
	err       error
	code      int
	uncertain bool
}

func checkTerminalAnswer(t *testing.T, tc terminalAnswer) {
	t.Helper()
	f := newTerminalFixture(t)
	f.folder = ""
	f.u.conn = &transport.FakeConnection{
		Responses: map[string]json.RawMessage{"tools/call": json.RawMessage(tc.raw)},
		Err:       tc.err,
	}
	w := f.call(t)
	if w.Code != tc.code || f.u.calls.Load() != 1 {
		t.Fatalf("call=%d %s, dispatches=%d", w.Code, w.Body, f.u.calls.Load())
	}
	if tc.raw != "" && w.Body.String() != tc.raw {
		t.Fatal("raw answer changed", w.Body)
	}
	if tc.err != nil && !strings.Contains(w.Body.String(), tc.err.Error()) {
		t.Fatal("lost error text", w.Body)
	}
	if strings.Contains(w.Body.String(), "the call may have run") != tc.uncertain {
		t.Fatal("wrong uncertainty advice", w.Body)
	}
}

func (f terminalFixture) backgroundPrepare(t *testing.T) <-chan error {
	t.Helper()
	return testutil.RunInBackground(func() error {
		w := f.post(t.Context(), daemon.ServerToolsPath)
		if w.Code != 200 {
			return errors.New(w.Body.String())
		}
		return nil
	})
}

func heldTerminalStart(entered, release chan struct{}, starts *atomic.Int32) openFunc {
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

type closedTerminalConn struct{ transport.FakeConnection }

func (*closedTerminalConn) IsClosed() bool { return true }
func TestTerminalPreparation_replacesAndClosesDeadFolderConnection(t *testing.T) {
	f := newTerminalFixture(t)
	owner, end := f.srv.acquireFolder(f.folder)
	defer end()
	dead := &closedTerminalConn{}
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

func TestTerminalPreparation_unavailableMainDeclines(t *testing.T) {
	for _, conn := range []transport.Connection{nil, &closedTerminalConn{}} {
		f := newTerminalFixture(t)
		f.u.conn = conn
		f.u.openLoopRunning = true
		if w := f.call(t); w.Code != 409 || f.u.calls.Load() != 0 {
			t.Fatalf("call=%d; dispatches=%d", w.Code, f.u.calls.Load())
		}
	}
}

func (f terminalFixture) backgroundCall(ctx context.Context) <-chan error {
	return testutil.RunInBackground(func() error {
		w := f.post(ctx, daemon.ServerCallPath)
		if w.Code != 422 {
			return fmt.Errorf("status %d", w.Code)
		}
		return nil
	})
}

func TestTerminalCallMayHaveRun(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"refused dial", &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}, false},
		{"unknown host", &net.OpError{Op: "dial", Err: &net.DNSError{IsNotFound: true}}, false},
		{"modern forbidden", &transport.HTTPStatusError{StatusCode: 403}, false},
		{"plain server error", &transport.HTTPStatusError{StatusCode: 500}, false},
		{"broken response", errors.New("unexpected EOF"), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.err
			if tc.name != "plain server error" {
				err = &transport.ConnectionError{Err: err}
			}
			if got := terminalCallMayHaveRun(err); got != tc.want {
				t.Fatalf("may have run = %v, want %v", got, tc.want)
			}
		})
	}
}
