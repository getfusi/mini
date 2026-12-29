//go:build test

package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/invoke"
	"github.com/getfusi/mini/internal/testutil"
	"github.com/getfusi/mini/internal/transport"
)

var pingOKResult = json.RawMessage(`{"content":[{"type":"text","text":"ok"}]}`)

func newPerSessionDispatch(t *testing.T, conn *transport.FakeConnection) (*Server, dispatchParams) {
	t.Helper()
	fakeClock := clock.NewFake()
	session := newSession(fakeClock)
	t.Cleanup(session.Close)
	upstream := &upstreamServer{
		cfg:   config.ServerConfig{Name: "svc", SessionMode: config.SessionModePerSession},
		clock: fakeClock,
	}
	session.SetConn(upstream, conn)
	cfg := config.DefaultConfig()
	cfg.ResponseDir = t.TempDir()
	srv := New(Params{
		Config: cfg, ConfigDir: t.TempDir(), Clock: fakeClock,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	t.Cleanup(srv.Close)
	return srv, dispatchParams{Upstream: upstream, Tool: "test", connOwner: session}
}

func TestCallPerSession_UnsupportedArgumentsFailBeforeUpstreamCall(t *testing.T) {
	conn := &transport.FakeConnection{
		LastParams: json.RawMessage(`{"sentinel":true}`),
		Responses: map[string]json.RawMessage{
			"tools/call": json.RawMessage(`{"content":[{"type":"text","text":"ok"}]}`),
		},
	}
	srv, call := newPerSessionDispatch(t, conn)
	call.Args = map[string]any{"unsupported": make(chan int)}

	_, err := srv.callOwned(t.Context(), call)
	var unsupported *json.UnsupportedTypeError
	if !errors.As(err, &unsupported) {
		t.Fatalf("callOwned error = %v, want json.UnsupportedTypeError", err)
	}
	if string(conn.LastParams) != `{"sentinel":true}` {
		t.Fatalf("upstream Call params = %s, want unchanged sentinel because Call was not invoked", conn.LastParams)
	}
}

func TestCallPerSession_toolErrorResultReturnsRawWithToolError(t *testing.T) {
	result := json.RawMessage(`{"isError":true,"content":[{"type":"text","text":"boom"}]}`)
	conn := &transport.FakeConnection{Responses: map[string]json.RawMessage{"tools/call": result}}
	srv, call := newPerSessionDispatch(t, conn)

	raw, err := srv.callOwned(t.Context(), call)
	if !errors.Is(err, invoke.ErrToolReturnedError) {
		t.Fatalf("callOwned error = %v, want ErrToolReturnedError", err)
	}
	if string(raw) != string(result) {
		t.Fatalf("callOwned raw = %s, want the upstream result unchanged", raw)
	}
}

func TestCallPerSession_forwardsRetryFieldsAndReturnsTheInputRequest(t *testing.T) {
	result := json.RawMessage(`{"resultType":"input_required","inputRequests":{},"requestState":"s1"}`)
	conn := &transport.FakeConnection{Responses: map[string]json.RawMessage{"tools/call": result}}
	srv, call := newPerSessionDispatch(t, conn)
	call.MRTR = &transport.ToolCallMRTR{
		InputResponses: json.RawMessage(`{"r1":{}}`),
		RequestState:   json.RawMessage(`"s0"`),
	}

	raw, err := srv.callOwned(t.Context(), call)
	if !errors.Is(err, invoke.ErrInputRequired) || string(raw) != string(result) {
		t.Fatalf("callOwned = %s, %v; want the upstream input request and ErrInputRequired", raw, err)
	}
	want := `{"name":"test","arguments":null,"inputResponses":{"r1":{}},"requestState":"s0"}`
	if string(conn.LastParams) != want {
		t.Fatalf("per-session upstream received %s, want %s", conn.LastParams, want)
	}
}

func TestDispatchPerSession_CapabilityErrorPreservesConnectionForNextCall(t *testing.T) {
	upstreamErr := &transport.RPCError{
		Code: transport.CodeMissingRequiredClientCapability, Message: "form elicitation required",
		Data: json.RawMessage(`{"requiredCapabilities":{"elicitation":{"form":{}}}}`),
	}
	result := json.RawMessage(`{"resultType":"complete","content":[{"type":"text","text":"confirmed"}]}`)
	conn := &transport.FakeConnection{
		Responses: map[string]json.RawMessage{"tools/call": result}, Err: upstreamErr,
	}
	srv, call := newPerSessionDispatch(t, conn)
	call.MRTR = &transport.ToolCallMRTR{}

	if raw, err := srv.callBySessionMode(t.Context(), call); !errors.Is(err, upstreamErr) || len(raw) != 0 {
		t.Fatalf("first call = %s, %#v; want the original capability error and no result", raw, err)
	}
	if call.connOwner.Conn(call.Upstream) != conn || conn.Closed {
		t.Fatal("capability error evicted or closed the per-session connection")
	}

	conn.SetError(nil)
	raw, err := srv.callBySessionMode(t.Context(), call)
	if err != nil || string(raw) != string(result) {
		t.Fatalf("follow-up call = %s, %v; want successful result on the retained connection", raw, err)
	}
	if call.connOwner.Conn(call.Upstream) != conn || conn.Closed {
		t.Fatal("follow-up call did not retain the same usable connection")
	}
}

func TestCallPerSession_aCallWaitingForAnotherCallsDial_returnsWhenCancelled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		session := newSession(clock.NewFake())
		defer session.Close()
		release := make(chan struct{})
		defer close(release)
		upstream := upstreamNamed("svc")
		upstream.clock = clock.NewFake()
		upstream.open = func(context.Context, config.ServerConfig, string) (transport.Connection, transport.ToolList, error) {
			<-release
			return nil, transport.ToolList{}, errors.New("dial failed")
		}
		srv := &Server{logger: discardLogger()}
		call := dispatchParams{Upstream: upstream, Tool: "test", connOwner: session}
		callWith := func(ctx context.Context) func() error {
			return func() error {
				_, err := srv.callOwned(ctx, call)
				return err
			}
		}

		testutil.RunInBackground(callWith(context.Background()))
		synctest.Wait()
		ctx, cancel := context.WithCancel(context.Background())
		second := testutil.RunInBackground(callWith(ctx))
		synctest.Wait()
		cancel()
		synctest.Wait()

		select {
		case err := <-second:
			if !errors.Is(err, context.Canceled) {
				t.Errorf("second call error = %v, want context.Canceled while the first call is still dialing", err)
			}
		default:
			t.Error("the second call kept waiting for the first call's dial after its context was cancelled")
		}
	})
}

func TestCallPerSession_aCallToAReplacement_doesNotUseTheReplacedServersConnection(t *testing.T) {
	oldConn := &transport.FakeConnection{Responses: map[string]json.RawMessage{"tools/call": pingOKResult}}
	srv, call := newPerSessionDispatch(t, oldConn)
	replacementConn := &transport.FakeConnection{Responses: map[string]json.RawMessage{"tools/call": pingOKResult}}
	replacement := &upstreamServer{cfg: call.Upstream.cfg, clock: call.Upstream.clock}
	replacement.open = func(context.Context, config.ServerConfig, string) (transport.Connection, transport.ToolList, error) {
		return replacementConn, transport.ToolList{}, nil
	}
	call.Upstream = replacement

	if _, err := srv.callOwned(t.Context(), call); err != nil {
		t.Fatalf("call to the replacement: %v", err)
	}
	if oldConn.LastParams != nil {
		t.Error("the replaced server's connection got the call, want it left unused")
	}
	if replacementConn.LastParams == nil {
		t.Error("the replacement's own connection did not get the call")
	}
}

func TestCallPerSession_concurrentFirstCalls_dialOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		session := newSession(clock.NewFake())
		defer session.Close()
		conn := &transport.FakeConnection{Responses: map[string]json.RawMessage{"tools/call": pingOKResult}}
		release := make(chan struct{})
		var dials atomic.Int32
		upstream := upstreamNamed("svc")
		upstream.clock = clock.NewFake()
		upstream.open = func(context.Context, config.ServerConfig, string) (transport.Connection, transport.ToolList, error) {
			dials.Add(1)
			<-release
			return conn, transport.ToolList{}, nil
		}
		srv := &Server{logger: discardLogger()}
		call := dispatchParams{Upstream: upstream, Tool: "test", connOwner: session}
		callOnce := func() error {
			_, err := srv.callOwned(context.Background(), call)
			return err
		}

		first, second := testutil.RunInBackground(callOnce), testutil.RunInBackground(callOnce)
		synctest.Wait()
		close(release)

		if err1, err2 := <-first, <-second; err1 != nil || err2 != nil {
			t.Fatalf("calls = %v, %v; want both to succeed", err1, err2)
		}
		if got := dials.Load(); got != 1 {
			t.Errorf("dials = %d, want 1: the second call must wait for the first call's dial and reuse it", got)
		}
	})
}

func TestDispatch_simultaneousFirstCallsFromChatsInAFolder_startOneProcess(t *testing.T) {
	// Two processes start only if two chats look for one at the same instant, which a single try rarely hits.
	for range 50 {
		synctest.Test(t, checkFirstCallsStartOneProcess)
	}
}

func checkFirstCallsStartOneProcess(t *testing.T) {
	const chats = 10
	srv, server, project := newInternalTestServer(t), newStartRecorder(command("svc")), t.TempDir()
	starts, callNow, finishStart := make(chan string, chats), make(chan struct{}), make(chan struct{})
	server.upstream.open = func(_ context.Context, _ config.ServerConfig, dir string) (
		transport.Connection, transport.ToolList, error,
	) {
		starts <- dir
		<-finishStart
		return answeringConn(), transport.ToolList{}, nil
	}
	// Looking through many folders takes long enough for the chats' lookups to overlap.
	for i := range 100 {
		_, release := srv.sessionsByFolder.acquireForFolder(serverFolder{path: fmt.Sprint("other folder ", i)})
		release()
	}
	calls := make([]<-chan error, chats)
	for i := range calls {
		call := dispatchParams{
			Upstream: server.upstream, Tool: "ping", Session: chatIn(srv, fmt.Sprint("chat", i), project),
		}
		calls[i] = testutil.RunInBackground(func() error {
			<-callNow
			_, _, err := srv.dispatchRaw(t.Context(), call)
			return err
		})
	}

	synctest.Wait()
	close(callNow)
	synctest.Wait()
	close(finishStart)

	for i, call := range calls {
		if err := <-call; err != nil {
			t.Errorf("chat %d's call = %v, want it to succeed", i, err)
		}
	}
	if len(starts) != 1 {
		t.Fatalf("%d processes started for the folder, want one that every chat shares", len(starts))
	}
	if dir := <-starts; !serverFolderAt(dir).same(serverFolderAt(project)) {
		t.Fatalf("the process started in %q, want the chats' folder %q", dir, project)
	}
}

func TestCallPerSession_aConnectionError_closesAndForgetsTheSessionsConnection(t *testing.T) {
	conn := &transport.FakeConnection{Err: &transport.ConnectionError{Err: errors.New("connection reset")}}
	srv, call := newPerSessionDispatch(t, conn)

	if _, err := srv.callOwned(t.Context(), call); !transport.IsConnectionError(err) {
		t.Fatalf("call error = %v, want the upstream's connection error", err)
	}
	if !conn.Closed {
		t.Error("the failed connection was left open")
	}
	if call.connOwner.Conn(call.Upstream) != nil {
		t.Error("the session kept the failed connection, want the next call to dial a new one")
	}
}

func TestCallPerSession_whileTheSharedConnectionIsDown_stillDialsItsOwn(t *testing.T) {
	sessionConn := &transport.FakeConnection{Responses: map[string]json.RawMessage{"tools/call": pingOKResult}}
	upstream := upstreamNamed("svc")
	upstream.clock = clock.NewFake()
	upstream.open = func(context.Context, config.ServerConfig, string) (transport.Connection, transport.ToolList, error) {
		return sessionConn, transport.ToolList{}, nil
	}
	session := newSession(clock.NewFake())
	t.Cleanup(session.Close)
	srv := &Server{logger: discardLogger()}
	if upstream.currentConn() != nil || upstream.group.Stopped() {
		t.Fatal("setup: want a running server with no shared connection")
	}

	_, err := srv.callOwned(t.Context(), dispatchParams{Upstream: upstream, Tool: "test", connOwner: session})
	if err != nil {
		t.Fatalf("call = %v, want the session to dial its own connection", err)
	}
	if sessionConn.LastParams == nil {
		t.Error("the session's own connection did not get the call")
	}
}

func TestDispatch_aFoldersCopyThatExitsWhileTheMainProcessRuns_suggestsSharedMode(t *testing.T) {
	exited := fmt.Errorf("upstream exited: %w", &transport.ConnectionError{Err: errors.New("connection closed")})
	exits := func(context.Context) error { return exited }
	perSession := config.ServerConfig{Name: "svc", Command: "svc", SessionMode: config.SessionModePerSession}
	const hint = "if svc can only run one copy at a time, set session_mode: shared in "
	for name, tc := range map[string]struct {
		sc       config.ServerConfig
		upstream func(*upstreamServer)
		fail     func(context.Context) error
		want     bool
	}{
		"the copy exits":              {fail: exits, want: true},
		"no main process":             {fail: exits, upstream: func(u *upstreamServer) { u.conn = nil }},
		"main process reconnecting":   {fail: exits, upstream: func(u *upstreamServer) { u.openLoopRunning = true }},
		"main process can't be used":  {fail: exits, upstream: func(u *upstreamServer) { u.ready = false }},
		"per_session server":          {fail: exits, sc: perSession},
		"the copy never answers":      {fail: untilCancelled, sc: config.ServerConfig{HandshakeTimeout: "10ms"}},
		"the copy answers with error": {fail: func(context.Context) error { return errors.New("unsupported version") }},
	} {
		t.Run(name, func(t *testing.T) {
			tc.sc.Name, tc.sc.Command = "svc", "svc"
			srv, server := newInternalTestServer(t), newStartRecorder(tc.sc)
			if tc.upstream != nil {
				tc.upstream(server.upstream)
			}
			server.upstream.open = func(ctx context.Context, _ config.ServerConfig, _ string) (
				transport.Connection, transport.ToolList, error,
			) {
				return nil, transport.ToolList{}, tc.fail(ctx)
			}

			_, _, err := srv.dispatchRaw(t.Context(), dispatchParams{
				Upstream: server.upstream, Tool: "ping", Session: chatIn(srv, "chat", t.TempDir()),
			})

			if err == nil || strings.Contains(err.Error(), hint+srv.serverFilePath("svc")) != tc.want {
				t.Errorf("error = %v, want the suggestion: %v", err, tc.want)
			}
			if tc.want && !errors.Is(err, exited) {
				t.Errorf("error = %v, want the original error kept", err)
			}
		})
	}
}

// A process stopped at the deadline also loses its connection.
func untilCancelled(ctx context.Context) error {
	<-ctx.Done()
	return &transport.ConnectionError{Err: ctx.Err()}
}

func TestDispatch_aCopyThatNeverRan_doesNotSuggestSharedMode(t *testing.T) {
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	missingFolder := filepath.Join(t.TempDir(), "missing")
	for name, tc := range map[string]struct {
		ctx             context.Context
		command, folder string
	}{
		"missing command": {ctx: t.Context(), command: "mini-test-no-such-command", folder: t.TempDir()},
		"deleted folder":  {ctx: t.Context(), command: "/bin/sh", folder: missingFolder},
		"cancelled call":  {ctx: cancelled, command: "/bin/sh", folder: t.TempDir()},
	} {
		t.Run(name, func(t *testing.T) {
			srv, server := newInternalTestServer(t), newStartRecorder(command(tc.command))
			server.upstream.open = srv.openUpstream

			_, _, err := srv.dispatchRaw(tc.ctx, dispatchParams{
				Upstream: server.upstream, Tool: "ping", Session: chatIn(srv, "chat", tc.folder),
			})

			if err == nil || strings.Contains(err.Error(), "session_mode") {
				t.Errorf("error = %v, want the start's own error only", err)
			}
		})
	}
}

func TestDispatchPerSession_aStartLongerThanToolTimeout_stillRunsTheCall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		conn := &transport.FakeConnection{Responses: map[string]json.RawMessage{"tools/call": pingOKResult}}
		upstream := upstreamNamed("svc")
		upstream.clock = clock.NewFake()
		upstream.cfg.Command = "svc-mcp"
		upstream.cfg.SessionMode = config.SessionModePerSession
		upstream.cfg.ToolTimeout = "1s"
		upstream.open = func(ctx context.Context, _ config.ServerConfig, _ string) (
			transport.Connection, transport.ToolList, error,
		) {
			select {
			case <-time.After(2 * time.Second):
				return conn, transport.ToolList{}, nil
			case <-ctx.Done():
				return nil, transport.ToolList{}, ctx.Err()
			}
		}
		session := newSession(clock.NewFake())
		defer session.Close()
		srv := &Server{logger: discardLogger(), clock: clock.NewFake()}

		_, _, err := srv.dispatchRaw(t.Context(), dispatchParams{Upstream: upstream, Tool: "test", Session: session})
		if err != nil {
			t.Fatalf("call = %v, want it to run once its server has started", err)
		}
	})
}
