//go:build test

package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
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
	return srv, dispatchParams{Upstream: upstream, Tool: "test", Session: session}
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

	_, err := srv.callPerSession(t.Context(), call)
	var unsupported *json.UnsupportedTypeError
	if !errors.As(err, &unsupported) {
		t.Fatalf("callPerSession error = %v, want json.UnsupportedTypeError", err)
	}
	if string(conn.LastParams) != `{"sentinel":true}` {
		t.Fatalf("upstream Call params = %s, want unchanged sentinel because Call was not invoked", conn.LastParams)
	}
}

func TestCallPerSession_toolErrorResultReturnsRawWithToolError(t *testing.T) {
	result := json.RawMessage(`{"isError":true,"content":[{"type":"text","text":"boom"}]}`)
	conn := &transport.FakeConnection{Responses: map[string]json.RawMessage{"tools/call": result}}
	srv, call := newPerSessionDispatch(t, conn)

	raw, err := srv.callPerSession(t.Context(), call)
	if !errors.Is(err, invoke.ErrToolReturnedError) {
		t.Fatalf("callPerSession error = %v, want ErrToolReturnedError", err)
	}
	if string(raw) != string(result) {
		t.Fatalf("callPerSession raw = %s, want the upstream result unchanged", raw)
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

	raw, err := srv.callPerSession(t.Context(), call)
	if !errors.Is(err, invoke.ErrInputRequired) || string(raw) != string(result) {
		t.Fatalf("callPerSession = %s, %v; want the upstream input request and ErrInputRequired", raw, err)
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
	if call.Session.Conn(call.Upstream) != conn || conn.Closed {
		t.Fatal("capability error evicted or closed the per-session connection")
	}

	conn.SetError(nil)
	raw, err := srv.callBySessionMode(t.Context(), call)
	if err != nil || string(raw) != string(result) {
		t.Fatalf("follow-up call = %s, %v; want successful result on the retained connection", raw, err)
	}
	if call.Session.Conn(call.Upstream) != conn || conn.Closed {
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
		call := dispatchParams{Upstream: upstream, Tool: "test", Session: session}
		callWith := func(ctx context.Context) func() error {
			return func() error {
				_, err := srv.callPerSession(ctx, call)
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

	if _, err := srv.callPerSession(t.Context(), call); err != nil {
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
		call := dispatchParams{Upstream: upstream, Tool: "test", Session: session}
		callOnce := func() error {
			_, err := srv.callPerSession(context.Background(), call)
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

func TestCallPerSession_aConnectionError_closesAndForgetsTheSessionsConnection(t *testing.T) {
	conn := &transport.FakeConnection{Err: &transport.ConnectionError{Err: errors.New("connection reset")}}
	srv, call := newPerSessionDispatch(t, conn)

	if _, err := srv.callPerSession(t.Context(), call); !transport.IsConnectionError(err) {
		t.Fatalf("call error = %v, want the upstream's connection error", err)
	}
	if !conn.Closed {
		t.Error("the failed connection was left open")
	}
	if call.Session.Conn(call.Upstream) != nil {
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

	_, err := srv.callPerSession(t.Context(), dispatchParams{Upstream: upstream, Tool: "test", Session: session})
	if err != nil {
		t.Fatalf("call = %v, want the session to dial its own connection", err)
	}
	if sessionConn.LastParams == nil {
		t.Error("the session's own connection did not get the call")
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
