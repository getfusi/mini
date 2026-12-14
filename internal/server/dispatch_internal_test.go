//go:build test

package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"

	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/invoke"
	"github.com/getfusi/mini/internal/testutil"
	"github.com/getfusi/mini/internal/transport"
)

func newPerSessionDispatch(t *testing.T, conn *transport.FakeConnection) (*Server, dispatchParams) {
	t.Helper()
	fakeClock := clock.NewFake()
	session := newSession(fakeClock)
	t.Cleanup(session.Close)
	session.SetConn("svc", conn)
	cfg := config.DefaultConfig()
	cfg.ResponseDir = t.TempDir()
	srv := New(Params{
		Config: cfg, ConfigDir: t.TempDir(), Clock: fakeClock,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	t.Cleanup(srv.Close)
	return srv, dispatchParams{
		Upstream: &upstreamServer{
			cfg:   config.ServerConfig{Name: "svc", SessionMode: config.SessionModePerSession},
			clock: fakeClock,
		},
		Tool: "test", Session: session,
	}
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
	if call.Session.Conn("svc") != conn || conn.Closed {
		t.Fatal("capability error evicted or closed the per-session connection")
	}

	conn.SetError(nil)
	raw, err := srv.callBySessionMode(t.Context(), call)
	if err != nil || string(raw) != string(result) {
		t.Fatalf("follow-up call = %s, %v; want successful result on the retained connection", raw, err)
	}
	if call.Session.Conn("svc") != conn || conn.Closed {
		t.Fatal("follow-up call did not retain the same usable connection")
	}
}

func TestCallPerSession_aCallWaitingForAnotherCallsDial_returnsWhenCancelled(t *testing.T) {
	srv, call := newPerSessionDispatch(t, &transport.FakeConnection{})
	call.Session = newSession(clock.NewFake())
	t.Cleanup(call.Session.Close)
	dialing, release := make(chan struct{}), make(chan struct{})
	startDialing, releaseDial := sync.OnceFunc(func() { close(dialing) }), sync.OnceFunc(func() { close(release) })
	t.Cleanup(releaseDial)
	call.Upstream.open = func(context.Context) (transport.Connection, transport.ToolList, error) {
		startDialing()
		<-release
		return nil, transport.ToolList{}, errors.New("dial failed")
	}
	callIn := func(ctx context.Context) func() error {
		return func() error {
			_, err := srv.callPerSession(ctx, call)
			return err
		}
	}

	first := testutil.RunInBackground(callIn(t.Context()))
	testutil.WaitForReceive(t, dialing, "the first call to start dialing")
	ctx, cancel := context.WithCancel(t.Context())
	second := testutil.RunInBackground(callIn(ctx))
	cancel()

	if err := testutil.WaitForReceive(t, second, "the cancelled second call"); !errors.Is(err, context.Canceled) {
		t.Errorf("second call error = %v, want context.Canceled while the first call is still dialing", err)
	}
	releaseDial()
	testutil.WaitForReceive(t, first, "the first call")
}
