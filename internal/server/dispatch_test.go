//go:build test

package server_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/mcptest"
	"github.com/getfusi/mini/internal/server"
	"github.com/getfusi/mini/internal/testutil"
)

func TestPerSession_rpcErrorKeepsConn(t *testing.T) {
	var calls atomic.Int32
	up := mcptest.NewHTTP(t, mcptest.Upstream{Tools: pingTools, Methods: map[string]mcptest.Method{
		"tools/call": func(mcptest.Request) mcptest.Reply {
			if calls.Add(1) == 2 {
				return mcptest.Reply{Error: &mcptest.Error{Code: -32602, Message: "bad args"}}
			}
			return pongResult
		},
	}})
	call := pingCall(t, servePerSession(t, up.URL))
	baseline := initializeCount(up)

	httpExecToolText(call)
	httpExecToolText(call)
	httpExecToolText(call)

	if got := initializeCount(up); got != baseline+1 {
		t.Errorf("RPC error should not redial per-session conn: expected %d dials, got %d", baseline+1, got)
	}
}

func TestPerSession_aConnectionThatFailsToListToolsIsNotKeptForTheSession(t *testing.T) {
	var failListOnDial atomic.Int64
	var up *mcptest.Server
	up = mcptest.NewHTTP(t, mcptest.Upstream{Methods: map[string]mcptest.Method{
		"tools/list": func(mcptest.Request) mcptest.Reply {
			if initializeCount(up) == failListOnDial.Load() {
				return mcptest.Reply{Error: &mcptest.Error{Code: -32603, Message: "not ready"}}
			}
			return mcptest.Reply{Result: map[string]any{"tools": pingTools}}
		},
		"tools/call": pongMethods["tools/call"],
	}})
	call := pingCall(t, servePerSession(t, up.URL))
	failListOnDial.Store(initializeCount(up) + 1)

	first := httpExecToolText(call)
	second := httpExecToolText(call)

	if first == "pong" {
		t.Fatalf("first call succeeded although its per-session connection failed tools/list")
	}
	if second != "pong" {
		t.Errorf("second call = %q, want pong", second)
	}
	if got, want := initializeCount(up), failListOnDial.Load()+1; got != want {
		t.Errorf(
			"upstream saw %d dials, want %d: the second call must dial again, not reuse the failed connection",
			got,
			want,
		)
	}
}

func TestPerSession_aServerReplacedDuringADial_servesTheSessionFromTheReplacement(t *testing.T) {
	var holdOnDial atomic.Int64
	held := newHeldStep(t)
	var old *mcptest.Server
	old = mcptest.NewHTTP(t, mcptest.Upstream{Methods: map[string]mcptest.Method{
		"tools/list": func(mcptest.Request) mcptest.Reply {
			if initializeCount(old) == holdOnDial.Load() {
				held.hold()
			}
			return mcptest.Reply{Result: map[string]any{"tools": pingTools}}
		},
		"tools/call": pongMethods["tools/call"],
	}})
	replacement := mcptest.NewHTTP(t, mcptest.Upstream{Tools: pingTools, Methods: pongMethods})
	srv, mini := newHTTPTestServer(t, server.Params{ConfigDir: t.TempDir()})
	svc := config.ServerConfig{
		Name: "svc", Transport: "http", URL: old.URL, SessionMode: config.SessionModePerSession,
	}
	if err := srv.AddUpstream(context.Background(), svc); err != nil {
		t.Fatalf("AddUpstream(old): %v", err)
	}
	call := pingCall(t, mini)
	holdOnDial.Store(initializeCount(old) + 1)

	firstDone := make(chan string, 1)
	go func() { firstDone <- httpExecToolText(call) }()
	held.awaitReached("the first call's dial to list the old server's tools")
	svc.URL = replacement.URL
	if err := srv.AddUpstream(context.Background(), svc); err != nil {
		t.Fatalf("AddUpstream(replacement): %v", err)
	}
	secondDone := make(chan string, 1)
	go func() { secondDone <- httpExecToolText(call) }()
	second := testutil.WaitForReceive(t, secondDone, "a call to the replacement while the old server's dial is held")
	held.release()
	first := testutil.WaitForReceive(t, firstDone, "the first call")

	if !strings.Contains(first, "reconfigured or removed") {
		t.Errorf("first call = %q, want it refused because the server changed while connecting", first)
	}
	if second != "pong" {
		t.Errorf("second call = %q, want pong from the replacement", second)
	}
	if got := old.Count("tools/call"); got != 0 {
		t.Errorf("old server got %d calls, want 0: the session kept the replaced server's connection", got)
	}
	if got := replacement.Count("tools/call"); got != 1 {
		t.Errorf("replacement got %d calls, want 1", got)
	}
}

func TestPerSession_aDialRefusedForAMissingLogin_isReportedAsNeedingALogin(t *testing.T) {
	var refuse atomic.Bool
	up := mcptest.NewHTTP(t, mcptest.Upstream{
		Tools: pingTools, Methods: pongMethods,
		Authorize: func(mcptest.Request) bool { return !refuse.Load() },
	})
	dir := t.TempDir()
	call := pingCall(t, servePerSessionIn(t, dir, up.URL))
	refuse.Store(true)

	text := httpExecToolText(call)

	if !strings.Contains(text, "mini login svc") {
		t.Errorf("call = %q, want the remedy `mini login svc`", text)
	}
	if !config.IsOAuthDetected(dir, "svc") {
		t.Error("the OAuth requirement wasn't recorded")
	}
}

func TestPerSession_anUpstreamThatStartsRefusingAnonymousCalls_isRedialedAndNeedsALogin(t *testing.T) {
	up, refuse := upstreamThatCanStartRefusing(t)
	configDir := t.TempDir()
	call := pingCall(t, servePerSessionIn(t, configDir, up.URL))
	if first := httpExecToolText(call); first != "pong" {
		t.Fatalf("first call = %q, want pong", first)
	}
	refuse.Store(true)

	if refused := httpExecToolText(call); refused == "pong" {
		t.Fatal("a call the upstream refused succeeded")
	}
	if redial := httpExecToolText(call); !strings.Contains(redial, "mini login svc") {
		t.Errorf("call after the refusal = %q, want the redial to report the remedy `mini login svc`", redial)
	}
	if !config.IsOAuthDetected(configDir, "svc") {
		t.Error("the redial did not record that svc now needs a login")
	}
}

func servePerSession(t *testing.T, url string) *httptest.Server {
	return servePerSessionIn(t, t.TempDir(), url)
}

func servePerSessionIn(t *testing.T, configDir, url string) *httptest.Server {
	t.Helper()
	return servePerSessionUpstream(t, configDir, config.ServerConfig{Name: "svc", Transport: "http", URL: url})
}

func servePerSessionUpstream(t *testing.T, configDir string, sc config.ServerConfig) *httptest.Server {
	t.Helper()
	srv, mini := newHTTPTestServer(t, server.Params{ConfigDir: configDir})
	sc.SessionMode = config.SessionModePerSession
	if err := srv.AddUpstream(context.Background(), sc); err != nil {
		t.Fatalf("AddUpstream: %v", err)
	}
	return mini
}

func pingCall(t *testing.T, mini *httptest.Server) httpExecToolTextParams {
	t.Helper()
	sid := initSession(t, mini)
	return httpExecToolTextParams{T: t, HTTPServer: mini, SessionID: sid, ServerName: "svc", Tool: "ping"}
}

// Long enough for a call on a busy machine, and short enough that a call that became slow fails its case.
const dispatchToolTimeout = "1s"

func TestDispatch_onlyAConnectionErrorReplacesTheConnection(t *testing.T) {
	for _, failure := range upstreamFailures {
		t.Run("shared/"+failure.name, func(t *testing.T) { checkSharedUpstreamFailure(t, failure) })
		t.Run("per_session/"+failure.name, func(t *testing.T) { checkPerSessionUpstreamFailure(t, failure) })
	}
}

func checkSharedUpstreamFailure(t *testing.T, failure upstreamFailure) {
	up := failingUpstream(t, failure)
	srv := miniWithUpstream(t, config.ServerConfig{
		Name: "svc", Transport: "http", URL: up.URL, ToolTimeout: dispatchToolTimeout,
	})
	before := connectionsOpened(up)
	assertCallSuccess(assertCallSuccessParams{
		T: t, Server: srv, ServerName: "svc", ToolName: "ping",
		WantSuccess: failure.wantCallSuccess,
	})
	if got := srv.IsOpening("svc"); got != failure.wantReconnect {
		t.Fatalf("reconnecting after the failed call = %v, want %v", got, failure.wantReconnect)
	}
	if failure.wantReconnect {
		return
	}
	assertCallSuccess(
		assertCallSuccessParams{T: t, Server: srv, ServerName: "svc", ToolName: "ping", WantSuccess: true},
	)
	if got := connectionsOpened(up); got != before {
		t.Errorf("upstream saw %d connections after the calls, want the same %d", got, before)
	}
}

func checkPerSessionUpstreamFailure(t *testing.T, failure upstreamFailure) {
	up := failingUpstream(t, failure)
	sc := config.ServerConfig{Name: "svc", Transport: "http", URL: up.URL, ToolTimeout: dispatchToolTimeout}
	call := pingCall(t, servePerSessionUpstream(t, t.TempDir(), sc))
	if first := httpExecToolText(call); (first == "pong") != failure.wantCallSuccess {
		t.Fatalf("first call = %q, want success: %v", first, failure.wantCallSuccess)
	}
	afterFirst := connectionsOpened(up)
	if second := httpExecToolText(call); second != "pong" {
		t.Fatalf("second call = %q, want pong", second)
	}
	if redialed := connectionsOpened(up) > afterFirst; redialed != failure.wantReconnect {
		t.Errorf("second call redialed = %v, want %v", redialed, failure.wantReconnect)
	}
}

type callOutcome struct {
	name          string
	upstream      func(*testing.T) *mcptest.Server
	wantErrors    int
	wantLastError string
}

// Every agent can read the status, so what a server says to one agent must stay out of it.
const (
	upstreamsOwnWords   = "cannot open the private document"
	callFailedForStatus = "the call failed; only the agent that made it got the error text"
)

func answersToolCall(reply mcptest.Reply) func(*testing.T) *mcptest.Server {
	return func(t *testing.T) *mcptest.Server {
		methods := map[string]mcptest.Method{"tools/call": func(mcptest.Request) mcptest.Reply { return reply }}
		return mcptest.NewHTTP(t, mcptest.Upstream{Tools: pingTools, Methods: methods})
	}
}

var callOutcomes = []callOutcome{
	{name: "success", upstream: func(t *testing.T) *mcptest.Server {
		return mcptest.NewHTTP(t, mcptest.Upstream{Tools: pingTools, Methods: pongMethods})
	}},
	{name: "tool error", upstream: answersToolCall(mcptest.Reply{Result: map[string]any{
		"isError": true, "content": []map[string]any{{"type": "text", "text": upstreamsOwnWords}},
	}}), wantErrors: 1, wantLastError: callFailedForStatus},
	{name: "JSON-RPC error", upstream: answersToolCall(mcptest.Reply{
		Error: &mcptest.Error{Code: -32000, Message: upstreamsOwnWords},
	}), wantErrors: 1, wantLastError: callFailedForStatus},
	{name: "unreadable answer", upstream: answersToolCall(mcptest.Reply{
		Status: http.StatusOK, Body: []byte(upstreamsOwnWords),
	}), wantErrors: 1, wantLastError: callFailedForStatus},
	{name: "HTTP error with a body", upstream: answersToolCall(mcptest.Reply{
		Status: http.StatusBadGateway, Body: []byte(upstreamsOwnWords),
	}), wantErrors: 1, wantLastError: "the server answered with HTTP status 502"},
	{name: "connection error", upstream: func(t *testing.T) *mcptest.Server {
		return failingUpstream(t, upstreamFailure{fail: answerDropped})
	}, wantErrors: 1, wantLastError: "the connection to the server closed or failed"},
	{name: "401", upstream: func(t *testing.T) *mcptest.Server {
		return failingUpstream(t, upstreamFailure{fail: answerUnauthorized})
	}, wantErrors: 1, wantLastError: "the server answered with HTTP status 401"},
	{name: "malformed HTTP reply", upstream: func(t *testing.T) *mcptest.Server {
		return failingUpstream(t, upstreamFailure{fail: answerMalformedHeader})
	}, wantErrors: 1, wantLastError: "the connection to the server closed or failed"},
	{name: "caller timeout", upstream: func(t *testing.T) *mcptest.Server {
		return failingUpstream(t, upstreamFailure{fail: answerNothingUntilCallerGivesUp})
	}, wantErrors: 1, wantLastError: "the call timed out"},
	{name: "input request", upstream: func(t *testing.T) *mcptest.Server {
		inputRequest := mcptest.Reply{Result: map[string]any{
			"resultType": "input_required", "inputRequests": map[string]any{}, "requestState": "s1",
		}}
		methods := map[string]mcptest.Method{"tools/call": func(mcptest.Request) mcptest.Reply { return inputRequest }}
		return mcptest.NewHTTP(t, mcptest.Upstream{Tools: pingTools, Methods: methods})
	}},
}

func TestDispatch_recordsEachCallAndItsFailureInStatus(t *testing.T) {
	for _, tc := range callOutcomes {
		t.Run("shared/"+tc.name, func(t *testing.T) { checkStatusAfterCall(t, tc, config.SessionModeShared) })
		t.Run("per_session/"+tc.name, func(t *testing.T) { checkStatusAfterCall(t, tc, config.SessionModePerSession) })
	}
}

func checkStatusAfterCall(t *testing.T, tc callOutcome, mode config.SessionMode) {
	srv := miniWithUpstream(t, config.ServerConfig{
		Name: "svc", Transport: "http", URL: tc.upstream(t).URL, ToolTimeout: dispatchToolTimeout, SessionMode: mode,
	})
	serve(t, srv, callTool("svc__ping", map[string]any{}))
	st := serverStatus(t, srv, "svc")
	if st["calls"] != float64(1) || st["errors"] != float64(tc.wantErrors) {
		t.Errorf("calls = %v, errors = %v, want 1 and %v", st["calls"], st["errors"], tc.wantErrors)
	}
	if lastCall, _ := st["last_call"].(string); !isRFC3339(lastCall) {
		t.Errorf("last_call = %v, want an RFC3339 time", st["last_call"])
	}
	checkStatusLastError(t, tc, st["last_error"])
}

func checkStatusLastError(t *testing.T, tc callOutcome, lastError any) {
	t.Helper()
	switch {
	case tc.wantErrors == 0 && lastError != nil:
		t.Errorf("last_error = %v, want none", lastError)
	case tc.wantErrors > 0 && lastError != tc.wantLastError:
		t.Errorf("last_error = %v, want %q", lastError, tc.wantLastError)
	}
}

func TestDispatch_aFailedDialAddsNoLatencyToStatus(t *testing.T) {
	srv, fakeClock := newFakeClockServer(t)
	var refuseDial atomic.Bool
	up := mcptest.NewHTTP(t, mcptest.Upstream{Methods: map[string]mcptest.Method{
		"tools/list": func(mcptest.Request) mcptest.Reply {
			if refuseDial.Swap(false) {
				fakeClock.Advance(30 * time.Second)
				return mcptest.Reply{Error: &mcptest.Error{Code: -32603, Message: "not ready"}}
			}
			return mcptest.Reply{Result: map[string]any{"tools": pingTools}}
		},
		"tools/call": pongMethods["tools/call"],
	}})
	sc := config.ServerConfig{Name: "svc", Transport: "http", URL: up.URL, SessionMode: config.SessionModePerSession}
	if err := srv.AddUpstream(t.Context(), sc); err != nil {
		t.Fatal(err)
	}
	refuseDial.Store(true)
	serve(t, srv, callTool("svc__ping", map[string]any{}))
	serve(t, srv, callTool("svc__ping", map[string]any{}))
	if st := serverStatus(t, srv, "svc"); st["calls"] != float64(1) || st["total_latency_ms"] != float64(0) {
		t.Errorf(
			"calls = %v, total_latency_ms = %v; want 1 and 0: the failed dial is no call",
			st["calls"],
			st["total_latency_ms"],
		)
	}
}

func isRFC3339(s string) bool {
	_, err := time.Parse(time.RFC3339, s)
	return err == nil
}

type legacy400 struct {
	name              string
	failure           upstreamFailure
	wantText          string
	wantReinitializes int
}

func TestDispatch_aLegacy400ThatPersistsOrAnswersTheCall_isTheToolsError(t *testing.T) {
	for _, tc := range []legacy400{
		{
			name:     "persisting in a fresh session",
			failure:  upstreamFailure{issuesSessionIDs: true, failEveryCall: true, fail: answerSessionRejected},
			wantText: "No valid session ID provided", wantReinitializes: 1,
		},
		{
			name:     "answering the call with its id",
			failure:  upstreamFailure{issuesSessionIDs: true, fail: answerRPCErrorStatus},
			wantText: "bad args",
		},
	} {
		t.Run("shared/"+tc.name, func(t *testing.T) { checkLegacy400(t, tc, pingShared) })
		t.Run("per_session/"+tc.name, func(t *testing.T) { checkLegacy400(t, tc, pingPerSession) })
	}
}

func checkLegacy400(t *testing.T, tc legacy400, open func(*testing.T, *mcptest.Server) func() string) {
	var rejectedSession atomic.Value
	failure := tc.failure
	failure.fail = func(c interceptedCall) {
		rejectedSession.Store(c.R.Header.Get("Mcp-Session-Id"))
		tc.failure.fail(c)
	}
	up := failingUpstream(t, failure)
	ping := open(t, up)
	initializesBefore, openedBefore := initializeCount(up), connectionsOpened(up)
	if text := ping(); !strings.Contains(text, tc.wantText) {
		t.Fatalf("call = %q, want the upstream's 400 %q", text, tc.wantText)
	}
	opened := connectionsOpened(up)
	if got := initializeCount(up) - initializesBefore - (opened - openedBefore); got != int64(tc.wantReinitializes) {
		t.Errorf("the call re-initialized %d times, want %d", got, tc.wantReinitializes)
	}
	next := ping()
	if connectionsOpened(up) != opened {
		t.Error("the call after the 400 ran on a new connection")
	}
	if tc.failure.failEveryCall {
		return
	}
	if got := up.Last("tools/call").Header.Get("Mcp-Session-Id"); next != "pong" || got != rejectedSession.Load() {
		t.Errorf("next call = %q in session %q, want pong in the session the 400 answered, %q",
			next, got, rejectedSession.Load())
	}
}

func pingShared(t *testing.T, up *mcptest.Server) func() string {
	srv := miniWithUpstream(t, config.ServerConfig{Name: "svc", Transport: "http", URL: up.URL})
	return func() string {
		text := toolResultText(t, serve(t, srv, callTool("svc__ping", map[string]any{})))
		if srv.IsOpening("svc") {
			t.Error("the call reconnected the upstream")
		}
		return text
	}
}

func pingPerSession(t *testing.T, up *mcptest.Server) func() string {
	sc := config.ServerConfig{Name: "svc", Transport: "http", URL: up.URL}
	call := pingCall(t, servePerSessionUpstream(t, t.TempDir(), sc))
	return func() string { return httpExecToolText(call) }
}

func miniWithUpstream(t *testing.T, sc config.ServerConfig) *server.Server {
	t.Helper()
	srv, _ := newFakeClockServer(t)
	if err := srv.AddUpstream(t.Context(), sc); err != nil {
		t.Fatal(err)
	}
	return srv
}
