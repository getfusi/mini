//go:build test

package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/invoke"
	"github.com/getfusi/mini/internal/testutil"
	"github.com/getfusi/mini/internal/transport"
)

var okResult = json.RawMessage(`{"content":[{"type":"text","text":"ok"}]}`)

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
	srv, call := newPerSessionDispatch(t, &transport.FakeConnection{})
	call.Session = newSession(clock.NewFake())
	t.Cleanup(call.Session.Close)
	dialStarted, release := make(chan struct{}), make(chan struct{})
	signalDialStarted := sync.OnceFunc(func() { close(dialStarted) })
	releaseDial := sync.OnceFunc(func() { close(release) })
	t.Cleanup(releaseDial)
	call.Upstream.open = func(context.Context) (transport.Connection, transport.ToolList, error) {
		signalDialStarted()
		<-release
		return nil, transport.ToolList{}, errors.New("dial failed")
	}
	callWith := func(ctx context.Context) func() error {
		return func() error {
			_, err := srv.callPerSession(ctx, call)
			return err
		}
	}

	first := testutil.RunInBackground(callWith(t.Context()))
	testutil.WaitForReceive(t, dialStarted, "the first call to start dialing")
	ctx, cancel := context.WithCancel(t.Context())
	second := testutil.RunInBackground(callWith(ctx))
	cancel()

	if err := testutil.WaitForReceive(t, second, "the cancelled second call"); !errors.Is(err, context.Canceled) {
		t.Errorf("second call error = %v, want context.Canceled while the first call is still dialing", err)
	}
	releaseDial()
	testutil.WaitForReceive(t, first, "the first call")
}

func TestCallPerSession_aCallToAReplacement_doesNotUseTheReplacedServersConnection(t *testing.T) {
	oldConn := &transport.FakeConnection{Responses: map[string]json.RawMessage{"tools/call": okResult}}
	srv, call := newPerSessionDispatch(t, oldConn)
	replacementConn := &transport.FakeConnection{Responses: map[string]json.RawMessage{"tools/call": okResult}}
	replacement := &upstreamServer{cfg: call.Upstream.cfg, clock: call.Upstream.clock}
	replacement.open = func(context.Context) (transport.Connection, transport.ToolList, error) {
		return replacementConn, transport.ToolList{}, nil
	}
	call.Upstream = replacement

	if _, err := srv.callPerSession(t.Context(), call); err != nil {
		t.Fatalf("call to the replacement: %v", err)
	}
	if oldConn.LastParams != nil || replacementConn.LastParams == nil {
		t.Errorf("the call went to the replaced server's connection, want the replacement's own")
	}
}

func TestCallPerSession_concurrentFirstCalls_dialOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		session := newSession(clock.NewFake())
		defer session.Close()
		conn := &transport.FakeConnection{Responses: map[string]json.RawMessage{"tools/call": okResult}}
		release := make(chan struct{})
		var dials atomic.Int32
		upstream := upstreamNamed("svc")
		upstream.clock = clock.NewFake()
		upstream.open = func(context.Context) (transport.Connection, transport.ToolList, error) {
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
