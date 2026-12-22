//go:build test

package transport

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/getfusi/mini/internal/testutil"
)

func TestHTTPSession_sessionExpiresTransparentRecovery(t *testing.T) {
	m, srv := newSessionServer(t)
	conn := mustLegacyHTTPConn(t, HTTPConnectionConfig{URL: srv.URL})
	mustPing(t, conn)

	m.expireSession(m.sessionID())
	mustPing(t, conn)

	inits := m.requestsWithMethod("initialize")
	if len(inits) != 2 {
		t.Fatalf("initialize count = %d, want 2", len(inits))
	}
	if inits[1].sessionID != "" {
		t.Errorf("second initialize carried session %q, want none", inits[1].sessionID)
	}
	if got := len(m.requestsWithMethod(NotificationInitialized)); got != 2 {
		t.Errorf("notifications/initialized count = %d, want 2", got)
	}
	pings := m.requestsWithMethod("ping")
	if last := pings[len(pings)-1]; last.sessionID != m.sessionID() {
		t.Errorf("retried ping carried session %q, want %q", last.sessionID, m.sessionID())
	}
}

func TestHTTPSession_renewalUsesNewlyNegotiatedVersion(t *testing.T) {
	m, srv := newSessionServer(t)
	conn := mustLegacyHTTPConn(t, HTTPConnectionConfig{URL: srv.URL})
	mustPing(t, conn)
	m.setProtocolVersion("2025-03-26")
	m.expireSession(m.sessionID())
	mustPing(t, conn)

	pings := m.requestsWithMethod("ping")
	if got := pings[len(pings)-1].protocolVersion; got != "2025-03-26" {
		t.Errorf("renewed ping header = %q, want 2025-03-26", got)
	}
	inits := m.requestsWithMethod("initialize")
	if got := inits[len(inits)-1].protocolVersion; got != "" {
		t.Errorf("renewal initialize header = %q, want none", got)
	}
}

func TestHTTPSession_400ToAToolCall_isResentOnlyWhenItSaysTheSessionIsUnknown(t *testing.T) {
	rpcError := func(id, message string) string {
		return fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"error":{"code":-32000,"message":%q}}`, id, message)
	}
	tests := []struct {
		name, body string
		wantCalls  int
	}{
		{"Python SDK's unknown session", "Bad Request: No valid session ID provided", 2},
		{"TypeScript SDK's unknown session", rpcError("null", "Bad Request: Server not initialized"), 2},
		{"an unknown session, with a trailing newline", "Invalid session ID\n", 2},
		{"plain text about the arguments", "title is required", 1},
		{"JSON that isn't JSON-RPC", `{"error":"title is required"}`, 1},
		{"a tool's own text about a session", "Session not found in the calendar, created a new one", 1},
		{"a tool's own JSON-RPC error about a session", rpcError("null", "Conference session not found"), 1},
		{"an answer too long to read whole", rpcError("REQUEST_ID", strings.Repeat("x", 5000)), 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := newSessionFake()
			var calls atomic.Int32
			srv := testutil.Serve(t, func(w http.ResponseWriter, r *http.Request) {
				if method, id := peekRPCRequest(r); method == "tools/call" && calls.Add(1) == 1 {
					w.WriteHeader(http.StatusBadRequest)
					fmt.Fprint(w, strings.Replace(tc.body, "REQUEST_ID", string(id), 1)) //nolint:errcheck
					return
				}
				m.handle(w, r)
			})
			conn := mustLegacyHTTPConn(t, HTTPConnectionConfig{URL: srv.URL})

			_, err := conn.Call(t.Context(), "tools/call", json.RawMessage(`{"name":"create"}`))

			if got := int(calls.Load()); got != tc.wantCalls {
				t.Errorf("the server got the tool call %d times, want %d", got, tc.wantCalls)
			}
			var statusErr *HTTPStatusError
			if resent := tc.wantCalls == 2; resent && err != nil {
				t.Errorf("call = %v, want success in the new session", err)
			} else if !resent && !errors.As(err, &statusErr) {
				t.Errorf("call = %v, want the server's own 400", err)
			}
		})
	}
}

func TestHTTPSession_unclear400ToAToolsList_isResentInANewSession(t *testing.T) {
	m := newSessionFake()
	srv := testutil.Serve(t, func(w http.ResponseWriter, r *http.Request) {
		if peekRPCMethod(r) == "tools/list" && r.Header.Get("Mcp-Session-Id") == "s1" {
			http.Error(w, "stale connection", http.StatusBadRequest)
			return
		}
		m.handle(w, r)
	})
	conn := mustLegacyHTTPConn(t, HTTPConnectionConfig{URL: srv.URL})

	if _, err := conn.Call(t.Context(), "tools/list", nil); err != nil {
		t.Errorf("tools/list = %v, want success in a new session", err)
	}
}

func TestHTTPSession_afterA400ThatWasNotResent_theNextToolCallStartsANewSession(t *testing.T) {
	m := newSessionFake()
	srv := testutil.Serve(t, func(w http.ResponseWriter, r *http.Request) {
		if method, _ := peekRPCRequest(r); method == "tools/call" && r.Header.Get("Mcp-Session-Id") == "s1" {
			http.Error(w, "stale connection", http.StatusBadRequest)
			return
		}
		m.handle(w, r)
	})
	conn := mustLegacyHTTPConn(t, HTTPConnectionConfig{URL: srv.URL})
	if _, err := conn.Call(t.Context(), "tools/call", nil); err == nil {
		t.Fatal("first call succeeded, want the server's 400")
	}

	if _, err := conn.Call(t.Context(), "tools/call", nil); err != nil {
		t.Errorf("second call = %v, want success in a new session", err)
	}
}

func TestHTTPSession_newSessionRejectedReturnsTypedError(t *testing.T) {
	m, srv := newSessionServer(t)
	conn := mustLegacyHTTPConn(t, HTTPConnectionConfig{URL: srv.URL})
	mustPing(t, conn)

	m.rejectEverySessionAfterHandshake()
	_, err := conn.Call(t.Context(), "ping", nil)

	var expiredErr *SessionExpiredError
	if !errors.As(err, &expiredErr) {
		t.Fatalf("err = %T %v, want *SessionExpiredError", err, err)
	}
	if got := m.initializeCount(); got != 2 {
		t.Errorf("initialize count = %d, want 2 (one re-init, no loop)", got)
	}
}

func TestHTTPSession_404WithoutSessionIsPlainError(t *testing.T) {
	m := newSessionFake()
	m.stopIssuingSessions()
	srv := testutil.Serve(t, func(w http.ResponseWriter, r *http.Request) {
		if peekRPCMethod(r) == "ping" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		m.handle(w, r)
	})
	conn := mustLegacyHTTPConn(t, HTTPConnectionConfig{URL: srv.URL})

	_, err := conn.Call(t.Context(), "ping", nil)

	if err == nil {
		t.Fatal("expected 404 error")
	}
	var expiredErr *SessionExpiredError
	if errors.As(err, &expiredErr) {
		t.Error("got *SessionExpiredError; want plain error (no session was sent)")
	}
}

func TestHTTPSession_concurrentCallsOnExpiredSessionShareOneReinit(t *testing.T) {
	m, srv := newSessionServer(t)
	conn := mustLegacyHTTPConn(t, HTTPConnectionConfig{URL: srv.URL})
	mustPing(t, conn)

	m.expireSession(m.sessionID())
	const goroutines = 8
	var wg sync.WaitGroup
	errs := make([]error, goroutines)
	for i := range goroutines {
		wg.Go(func() { _, errs[i] = conn.Call(t.Context(), "ping", nil) })
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Errorf("goroutine %d: %v", i, err)
		}
	}
	if got := m.initializeCount(); got != 2 {
		t.Errorf("initialize count = %d, want 2 (one re-init for all concurrent callers)", got)
	}
}

func TestHTTPSession_401DuringReinitHandshakeRefreshesAndSucceeds(t *testing.T) {
	m := newSessionFake()
	srv := testutil.Serve(t, func(w http.ResponseWriter, r *http.Request) {
		reinit := peekRPCMethod(r) == "initialize" && m.initializeCount() > 0
		if reinit && r.Header.Get("Authorization") != "Bearer new" {
			w.Header().Set("WWW-Authenticate", "Bearer realm=test")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		m.handle(w, r)
	})
	provider := &fakeAuthProvider{current: "Bearer old", next: "Bearer new"}
	conn := mustLegacyHTTPConn(t, HTTPConnectionConfig{
		URL: srv.URL, AuthProvider: provider, AuthHeaderName: "Authorization",
	})
	mustPing(t, conn)

	m.expireSession(m.sessionID())
	mustPing(t, conn)

	if got := provider.refreshCount(); got != 1 {
		t.Errorf("auth refresh count = %d, want 1", got)
	}
	if got := m.initializeCount(); got != 2 {
		t.Errorf("sessions issued = %d, want 2", got)
	}
}

func TestHTTPSession_slowResponseEchoingTheOldSessionDoesNotReplaceTheNewOne(t *testing.T) {
	m := newSessionFake()
	slow := newRequestHold(t)
	srv := testutil.Serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && slow.blockIfArmed() {
			echoSessionWithOK(w, r)
			return
		}
		m.handle(w, r)
	})
	conn := mustLegacyHTTPConn(t, HTTPConnectionConfig{URL: srv.URL})
	mustPing(t, conn)
	slow.arm()
	slowPing := pingInBackground(t, conn)
	slow.awaitHeld(t)

	m.expireSession(m.sessionID())
	mustPing(t, conn)
	slow.release()
	awaitPing(t, slowPing)
	mustPing(t, conn)

	if got := m.initializeCount(); got != 2 {
		t.Errorf("initialize count = %d, want 2 (a stored stale session forces another re-init)", got)
	}
}

func echoSessionWithOK(w http.ResponseWriter, r *http.Request) {
	var req map[string]any
	json.NewDecoder(r.Body).Decode(&req) //nolint:errcheck
	w.Header().Set("Mcp-Session-Id", r.Header.Get("Mcp-Session-Id"))
	w.Write(okRPCResponse(req["id"])) //nolint:errcheck
}

func TestHTTPSession_reinitWithoutASessionStopsSendingTheOldOne(t *testing.T) {
	m, srv := newSessionServer(t)
	conn := mustLegacyHTTPConn(t, HTTPConnectionConfig{URL: srv.URL})
	mustPing(t, conn)

	m.stopIssuingSessions()
	m.expireSession(m.sessionID())
	mustPing(t, conn)
	mustPing(t, conn)

	if got := m.initializeCount(); got != 2 {
		t.Fatalf("initialize count = %d, want 2", got)
	}
	pings := m.requestsWithMethod("ping")
	for _, p := range pings[len(pings)-2:] {
		if p.sessionID != "" {
			t.Errorf("ping after a session-less re-init carried session %q, want none", p.sessionID)
		}
	}
}

func TestHTTPSession_reinitAnnouncesThatToolsMayHaveChanged(t *testing.T) {
	m, srv := newSessionServer(t)
	conn := mustLegacyHTTPConn(t, HTTPConnectionConfig{URL: srv.URL})
	var mu sync.Mutex
	var announced []string
	conn.SetNotificationHandler(func(n Notification) {
		mu.Lock()
		defer mu.Unlock()
		announced = append(announced, n.Method)
	})
	mustPing(t, conn)
	mustPing(t, conn)

	m.expireSession(m.sessionID())
	mustPing(t, conn)

	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(announced, []string{NotificationToolsChanged}) {
		t.Errorf("notifications = %v, want one %s after re-init only", announced, NotificationToolsChanged)
	}
}
