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
	"syscall"
	"testing"
	"time"

	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/configui"
	"github.com/getfusi/mini/internal/daemon"
	"github.com/getfusi/mini/internal/testutil"
	"github.com/getfusi/mini/internal/transport"
)

type cliFixture struct {
	srv    *Server
	u      *upstreamServer
	req    daemon.ServerToolRequest
	folder string
}

func newCLIFixture(t *testing.T) cliFixture {
	t.Helper()
	return newCLIFixtureFor(t, config.ServerConfig{Name: "svc", Command: "svc"})
}

func newCLIFixtureFor(t *testing.T, sc config.ServerConfig) cliFixture {
	t.Helper()
	s := newInternalTestServer(t)
	if err := s.AddConnection(t.Context(), sc, answeringConn()); err != nil {
		t.Fatal(err)
	}
	hash, err := sc.ConnectionHash(false)
	if err != nil {
		t.Fatal(err)
	}
	u := s.upstreams.get("svc")
	u.open = func(context.Context, config.ServerConfig, string) (transport.Connection, transport.ToolList, error) {
		return nil, transport.ToolList{}, errors.New("start failed; fix the command")
	}
	return cliFixture{
		srv: s, u: u,
		req: daemon.ServerToolRequest{Server: "svc", SettingsHash: hash}, folder: t.TempDir(),
	}
}

func (f cliFixture) post(ctx context.Context, path string) *httptest.ResponseRecorder {
	raw, _ := json.Marshal(f.req)
	r := httptest.NewRequest(http.MethodPost, "http://localhost"+path, bytes.NewReader(raw)).WithContext(ctx)
	r.Header.Set(daemon.FolderHeader, url.PathEscape(f.folder))
	w := httptest.NewRecorder()
	f.srv.ServeHTTP(w, r)
	return w
}

func (f cliFixture) prepare(t *testing.T) {
	t.Helper()
	if w := f.post(t.Context(), daemon.ServerPreparePath); w.Code != 200 {
		t.Fatalf("prepare = %d: %s", w.Code, w.Body)
	}
}

func (f cliFixture) call(t *testing.T) *httptest.ResponseRecorder {
	t.Helper()
	f.req.Call = &transport.ToolCallParams{
		Name:      "ping",
		Arguments: map[string]any{"id": json.Number("9007199254740993")},
	}
	return f.post(t.Context(), daemon.ServerCallPath)
}

func (f cliFixture) failOnStart(t *testing.T) {
	t.Helper()
	f.u.open = func(context.Context, config.ServerConfig, string) (transport.Connection, transport.ToolList, error) {
		t.Error("unexpected start")
		return nil, transport.ToolList{}, errors.New("start")
	}
}

func (f cliFixture) checkCallNotSent(t *testing.T) {
	t.Helper()
	if w := f.call(t); w.Code != 409 || f.u.calls.Load() != 0 {
		t.Fatalf("call = %d, dispatches=%d, want 409 and nothing sent", w.Code, f.u.calls.Load())
	}
}

func TestCLICall_withNoFolderProcessIsNotSentAndStartsNothing(t *testing.T) {
	f := newCLIFixture(t)
	f.failOnStart(t)
	f.checkCallNotSent(t)
}

func TestCLICall_afterASettingsEditIsNotSent(t *testing.T) {
	f := newCLIFixture(t)
	f.folder = ""
	f.u.mu.Lock()
	f.u.saved.Command = "changed"
	f.u.mu.Unlock()
	f.checkCallNotSent(t)
}

func TestFolderCall_keepsFolderAliveUntilFiveMinutesAfterCancellation(t *testing.T) {
	for name, call := range map[string]func(context.Context, cliFixture) error{
		"CLI": func(ctx context.Context, f cliFixture) error {
			f.req.Call = &transport.ToolCallParams{Name: "ping"}
			return <-f.backgroundCall(ctx)
		},
		"config page": func(ctx context.Context, f cliFixture) error {
			_, err := (configPageBackend{f.srv}).Call(ctx, configui.CallRequest{Server: "svc", Folder: f.folder, Tool: "ping"})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) { checkFolderCallLifetime(t, call) })
	}
}

func checkFolderCallLifetime(t *testing.T, call func(context.Context, cliFixture) error) {
	f := newCLIFixture(t)
	f.u.toolDefs = []transport.ToolDefinition{{Name: "ping"}}
	fc := clock.NewFake()
	f.srv.clock = fc
	f.srv.sessionsByFolder = newSessionStore(fc)
	c := &callUntilCancelled{FakeConnection: answeringConn(), entered: make(chan struct{})}
	owner, end := f.srv.sessionsByFolder.acquireForFolder(serverFolderAt(f.folder))
	owner.SetConn(f.u, c)
	end()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := testutil.RunInBackground(func() error { return call(ctx, f) })
	testutil.WaitForReceive(t, c.entered, "the call to reach the server")
	fc.Advance(time.Hour)
	f.srv.closeUnusedServers()
	if c.Closed {
		t.Fatal("closed active call")
	}
	cancel()
	if err := testutil.WaitForReceive(t, done, "cancelled request"); err != nil && !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	f.checkIdleCompletion(t, fc, c)
}

func (f cliFixture) checkIdleCompletion(t *testing.T, fc *clock.Fake, c *callUntilCancelled) {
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

func TestCLICall_returnsRawToolErrorsAndRPCFailures(t *testing.T) {
	for i, tc := range []cliAnswer{
		{raw: `{"content":[],"isError":true}`, code: 200},
		{err: &transport.RPCError{Code: -32602, Message: "unknown tool"}, code: 422, rpcCode: -32602},
		{err: &transport.ConnectionError{Err: errors.New("lost")}, code: 422, uncertain: true},
		{err: io.ErrUnexpectedEOF, code: 422},
	} {
		t.Run(fmt.Sprint(i), func(t *testing.T) { checkCLIAnswer(t, tc) })
	}
}

type cliAnswer struct {
	raw       string
	err       error
	code      int
	rpcCode   int
	uncertain bool
}

func checkCLIAnswer(t *testing.T, tc cliAnswer) {
	t.Helper()
	f := newCLIFixture(t)
	f.folder = ""
	conn := &transport.FakeConnection{
		Responses: map[string]json.RawMessage{"tools/call": json.RawMessage(tc.raw)},
		Err:       tc.err,
	}
	f.u.conn = conn
	w := f.call(t)
	if w.Code != tc.code || f.u.calls.Load() != 1 {
		t.Fatalf("call=%d %s, dispatches=%d", w.Code, w.Body, f.u.calls.Load())
	}
	if !strings.Contains(string(conn.LastParams), `"id":9007199254740993`) {
		t.Fatalf("arguments changed on the way to the server: %s", conn.LastParams)
	}
	if tc.raw != "" && w.Body.String() != tc.raw {
		t.Fatal("raw answer changed", w.Body)
	}
	if tc.err != nil && !strings.Contains(w.Body.String(), tc.err.Error()) {
		t.Fatal("lost error text", w.Body)
	}
	if tc.rpcCode != 0 && !strings.Contains(w.Body.String(), fmt.Sprintf(`"rpc_code":%d`, tc.rpcCode)) {
		t.Fatal("lost the server's error code", w.Body)
	}
	if strings.Contains(w.Body.String(), "the call may have run") != tc.uncertain {
		t.Fatal("wrong uncertainty advice", w.Body)
	}
}

type closedCLIConn struct{ transport.FakeConnection }

func (*closedCLIConn) IsClosed() bool { return true }

func TestCLICall_whileTheServerReconnectsIsNotSent(t *testing.T) {
	for _, conn := range []transport.Connection{nil, answeringConn()} {
		f := newCLIFixture(t)
		f.folder = ""
		f.u.conn, f.u.openLoopRunning = conn, true
		f.checkCallNotSent(t)
	}
}

func TestCLICall_onADeadMainConnectionIsNotSentAndReconnects(t *testing.T) {
	f := newCLIFixture(t)
	f.folder = ""
	f.u.conn = &closedCLIConn{}
	f.checkCallNotSent(t)
	if !f.u.isOpenLoopRunning() {
		t.Error("the dead connection wasn't reconnected, so every later command connects by itself")
	}
}

func TestCLICall_aLostMainConnectionIsReconnected(t *testing.T) {
	f := newCLIFixture(t)
	f.folder = ""
	f.u.conn = &transport.FakeConnection{Err: &transport.ConnectionError{Err: io.ErrUnexpectedEOF}}
	f.call(t)
	if !f.u.isOpenLoopRunning() {
		t.Error("the lost main connection wasn't reconnected")
	}
}

func TestCLICall_aLostFolderConnectionIsClosedAndForgotten(t *testing.T) {
	f := newCLIFixture(t)
	owner, end := f.srv.sessionsByFolder.acquireForFolder(serverFolderAt(f.folder))
	defer end()
	lost := &transport.FakeConnection{Err: &transport.ConnectionError{Err: io.ErrUnexpectedEOF}}
	owner.SetConn(f.u, lost)
	f.call(t)
	if !lost.Closed || owner.Conn(f.u) != nil {
		t.Errorf("closed = %v, still kept = %v; want the lost connection closed and forgotten",
			lost.Closed, owner.Conn(f.u) != nil)
	}
	if f.u.isOpenLoopRunning() {
		t.Error("losing a folder's process reconnected the main one")
	}
}

func TestCLICall_a401NamesTheLoginCommand(t *testing.T) {
	f := newCLIFixtureFor(t, config.ServerConfig{
		Name: "svc", Transport: config.TransportHTTP, URL: "https://mcp.example.com",
	})
	f.u.conn = &transport.FakeConnection{Err: &transport.UnauthorizedError{}}
	w := f.call(t)
	if w.Code != 422 || !strings.Contains(w.Body.String(), "svc needs a login; run `mini login svc`") {
		t.Fatalf("call = %d %s, want the login command", w.Code, w.Body)
	}
}

func (f cliFixture) backgroundCall(ctx context.Context) <-chan error {
	return testutil.RunInBackground(func() error {
		w := f.post(ctx, daemon.ServerCallPath)
		if w.Code != 422 {
			return fmt.Errorf("status %d", w.Code)
		}
		return nil
	})
}

func TestCLICallMayHaveRun(t *testing.T) {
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
			if got := cliCallMayHaveRun(err); got != tc.want {
				t.Fatalf("may have run = %v, want %v", got, tc.want)
			}
		})
	}
}
