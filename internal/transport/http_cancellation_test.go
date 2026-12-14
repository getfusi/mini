//go:build test

package transport

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/getfusi/mini/internal/clock"
)

type capturedCancellationRequest struct {
	Request
	Headers http.Header
}

func newJsonRPCServer(t *testing.T, handler func(http.ResponseWriter, *http.Request)) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(handler))
	t.Cleanup(srv.Close)
	return srv
}

func receiveCancellationRequest(t *testing.T, requests <-chan capturedCancellationRequest) capturedCancellationRequest {
	t.Helper()
	select {
	case req := <-requests:
		return req
	case <-time.After(3 * time.Second):
		t.Fatal("upstream did not receive the expected request")
		return capturedCancellationRequest{}
	}
}

func TestHTTPConnection_cancelledLegacyCall_sendsANoticeWithItsIDAndHeaders(t *testing.T) {
	for _, flush := range []bool{false, true} {
		t.Run(fmt.Sprint("response_started=", flush), func(t *testing.T) { checkHTTPLegacyCancellation(t, flush) })
	}
}

func checkHTTPLegacyCancellation(t *testing.T, flush bool) {
	requests := make(chan capturedCancellationRequest, 8)
	srv := newJsonRPCServer(t, func(w http.ResponseWriter, r *http.Request) {
		var req Request
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		if req.Method == "tools/call" && flush {
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
		}
		requests <- capturedCancellationRequest{Request: req, Headers: r.Header.Clone()}
		if req.Method == "tools/call" {
			<-r.Context().Done()
			return
		}
		if req.Method == NotificationCancelled {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write(okRPCResponse(req.ID))
	})
	provider := &fakeAuthProvider{current: "Bearer original", next: "Bearer refreshed"}
	conn := mustLegacyHTTPConn(
		t,
		HTTPConnectionConfig{
			URL:            srv.URL,
			Clock:          clock.System(),
			AuthProvider:   provider,
			AuthHeaderName: "Authorization",
			Headers:        map[string]string{"X-Custom": "kept"},
		},
	)
	conn.initialized = true
	conn.storeSessionID("original-session")
	ctx, cancel := context.WithCancel(t.Context())
	result := make(chan error, 1)
	go func() { _, err := conn.Call(ctx, "tools/call", nil); result <- err }()
	call := receiveCancellationRequest(t, requests)
	conn.storeSessionID("replacement-session")
	provider.setCurrentAuth("Bearer replacement")
	cancel()
	notice := receiveCancellationRequest(t, requests)
	assertHTTPCancellation(t, call, notice)
	if err := <-result; !errors.Is(err, context.Canceled) || IsConnectionError(err) {
		t.Fatalf("Call error = %v, want context.Canceled and no connection error", err)
	}
	if provider.refreshCount() != 0 || provider.authorizationCalls() != 1 {
		t.Fatal("cancellation entered authentication machinery")
	}
	if _, err := conn.Call(t.Context(), "ping", nil); err != nil {
		t.Fatal(err)
	}
	if next := receiveCancellationRequest(t, requests); next.Method != "ping" {
		t.Fatalf("unexpected retry: %s", next.Method)
	}
}

func assertHTTPCancellation(t *testing.T, call, notice capturedCancellationRequest) {
	t.Helper()
	var params CancelledParams
	if notice.Method != NotificationCancelled || notice.ID != nil || json.Unmarshal(notice.Params, &params) != nil ||
		!sameJSONID(params.RequestID, call.ID) {
		t.Fatalf("notice %+v does not cancel call %v", notice.Request, call.ID)
	}
	for _, key := range []string{"Authorization", "Mcp-Session-Id", "Mcp-Protocol-Version", "X-Custom"} {
		if got, want := notice.Headers.Get(key), call.Headers.Get(key); got == "" || got != want {
			t.Errorf("notice %s = %q, want %q", key, got, want)
		}
	}
}

func TestAbandonedByCaller_onlyALegacyRequestItsCallerGaveUpOn_isCancelled(t *testing.T) {
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	live := t.Context()
	call := func(method, modern string) httpCall {
		return httpCall{Request: Request{Method: method}, modernVersion: modern}
	}
	cases := []struct {
		name string
		ctx  context.Context
		call httpCall
		err  error
		want bool
	}{
		{
			name: "caller gave up mid-call",
			ctx:  cancelled,
			call: call("tools/call", ""),
			err:  fmt.Errorf("read: %w", context.Canceled),
			want: true,
		},
		{name: "initialize", ctx: cancelled, call: call("initialize", ""), err: context.Canceled, want: false},
		{
			name: "server/discover",
			ctx:  cancelled,
			call: call("server/discover", ""),
			err:  context.Canceled,
			want: false,
		},
		{
			name: "modern era",
			ctx:  cancelled,
			call: call("tools/call", ModernVersions[0]),
			err:  context.Canceled,
			want: false,
		},
		{
			name: "caller gave up after the response arrived",
			ctx:  cancelled,
			call: call("tools/call", ""),
			err:  nil,
			want: false,
		},
		{
			name: "caller gave up after another failure",
			ctx:  cancelled,
			call: call("tools/call", ""),
			err:  errors.New("EOF"),
			want: false,
		},
		{name: "caller still waiting", ctx: live, call: call("tools/call", ""), err: errors.New("EOF"), want: false},
	}
	for _, c := range cases {
		if got := abandonedByCaller(c.ctx, c.call, c.err); got != c.want {
			t.Errorf("%s: abandonedByCaller = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestHTTPConnection_cancellationNotice_neitherDelaysTheCallerNorOutlivesItsBound(t *testing.T) {
	requests := make(chan capturedCancellationRequest, 8)
	noticeAbandoned := make(chan struct{})
	srv := newJsonRPCServer(t, func(_ http.ResponseWriter, r *http.Request) {
		var req Request
		_ = json.NewDecoder(r.Body).Decode(&req)
		requests <- capturedCancellationRequest{Request: req}
		<-r.Context().Done()
		if req.Method == NotificationCancelled {
			close(noticeAbandoned)
		}
	})
	fakeClock := clock.NewFake()
	conn := mustLegacyHTTPConn(t, HTTPConnectionConfig{URL: srv.URL, Clock: fakeClock})
	ctx, cancel := context.WithCancel(t.Context())
	result := make(chan error, 1)
	go func() { _, err := conn.rpc(ctx, "tools/call", nil); result <- err }()
	_ = receiveCancellationRequest(t, requests)
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("rpc error = %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the caller waited for the cancellation notice")
	}
	if notice := receiveCancellationRequest(t, requests); notice.Method != NotificationCancelled {
		t.Fatalf("request after cancellation = %q", notice.Method)
	}
	fakeClock.Advance(upstreamCancelTimeout)
	select {
	case <-noticeAbandoned:
	case <-time.After(3 * time.Second):
		t.Fatal("cancellation notice kept waiting beyond its delivery deadline")
	}
}

func TestHTTPConnection_challengeOnTheNotice_isNotObserved(t *testing.T) {
	requests := make(chan Request, 4)
	srv := newJsonRPCServer(t, func(w http.ResponseWriter, r *http.Request) {
		var req Request
		_ = json.NewDecoder(r.Body).Decode(&req)
		requests <- req
		if req.Method == NotificationCancelled {
			w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		<-r.Context().Done()
	})
	provider := &observingAuthProvider{}
	conn := mustLegacyHTTPConn(t, HTTPConnectionConfig{
		URL: srv.URL, Clock: clock.System(), AuthProvider: provider, AuthHeaderName: "Authorization",
	})
	ctx, cancel := context.WithCancel(t.Context())
	result := make(chan error, 1)
	go func() {
		_, err := conn.send(ctx, httpCall{Request: Request{Method: "tools/call"}})
		result <- err
	}()
	select {
	case req := <-requests:
		if req.Method != "tools/call" {
			t.Fatalf("initial request = %q", req.Method)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("upstream did not receive the tool call")
	}
	cancel()
	select {
	case req := <-requests:
		if req.Method != NotificationCancelled {
			t.Fatalf("request after cancellation = %q", req.Method)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("upstream did not receive the cancellation")
	}
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("send error = %v", err)
	}
	if len(provider.observed) != 0 {
		t.Fatalf("cancellation challenge was observed: %#v", provider.observed)
	}
}

func TestHTTPConnection_unsentOrCompletedAttempt_sendsNoNotice(t *testing.T) {
	for _, outcome := range []string{"pre-cancelled", "success", "rpc-error", "backoff"} {
		t.Run(outcome, func(t *testing.T) { checkHTTPCompletedAttempt(t, outcome) })
	}
}

func checkHTTPCompletedAttempt(t *testing.T, outcome string) {
	requests := make(chan capturedCancellationRequest, 8)
	srv := newJsonRPCServer(t, func(w http.ResponseWriter, r *http.Request) {
		var req Request
		_ = json.NewDecoder(r.Body).Decode(&req)
		requests <- capturedCancellationRequest{Request: req}
		if req.Method == "tools/call" && outcome == "backoff" {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if req.Method == "tools/call" && outcome == "rpc-error" {
			_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%v,"error":{"code":-32603,"message":"failed"}}`, req.ID)
			return
		}
		_, _ = w.Write(okRPCResponse(req.ID))
	})
	fakeClock := clock.NewFake()
	conn := mustLegacyHTTPConn(t, HTTPConnectionConfig{URL: srv.URL, Clock: fakeClock})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if outcome == "pre-cancelled" {
		cancel()
	}
	result := make(chan error, 1)
	go func() { _, err := conn.rpc(ctx, "tools/call", nil); result <- err }()
	if outcome != "pre-cancelled" {
		_ = receiveCancellationRequest(t, requests)
	}
	if outcome == "backoff" {
		wait, stop := context.WithTimeout(t.Context(), 3*time.Second)
		defer stop()
		if err := fakeClock.BlockUntilContext(wait, 1); err != nil {
			t.Fatal(err)
		}
		cancel()
	}
	err := <-result
	if (outcome == "success") != (err == nil) {
		t.Fatalf("%s error = %v", outcome, err)
	}
	cancel()
	if _, err := conn.rpc(t.Context(), "ping", nil); err != nil {
		t.Fatal(err)
	}
	if next := receiveCancellationRequest(t, requests); next.Method != "ping" {
		t.Fatalf("unexpected cancellation: %s", next.Method)
	}
}
