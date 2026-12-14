//go:build test

package server_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/mcptest"
	"github.com/getfusi/mini/internal/server"
)

var (
	pongResult  = mcptest.Reply{Result: map[string]any{"content": []map[string]any{{"type": "text", "text": "pong"}}}}
	pongMethods = map[string]mcptest.Method{"tools/call": func(mcptest.Request) mcptest.Reply { return pongResult }}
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

	if !strings.Contains(text, "mini auth svc") {
		t.Errorf("call = %q, want the remedy `mini auth svc`", text)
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
	if redial := httpExecToolText(call); !strings.Contains(redial, "mini auth svc") {
		t.Errorf("call after the refusal = %q, want the redial to report the remedy `mini auth svc`", redial)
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

func initializeCount(up *mcptest.Server) int64 {
	return int64(up.Count("initialize"))
}

func dropConn(t *testing.T, w http.ResponseWriter) bool {
	t.Helper()
	conn, _, err := http.NewResponseController(w).Hijack()
	if err != nil {
		t.Errorf("hijack: %v", err)
		return false
	}
	conn.Close() //nolint:errcheck,gosec // the abrupt close is the point
	return true
}

type upstreamFailure struct {
	name             string
	modern           bool
	issuesSessionIDs bool
	failEveryCall    bool
	toolTimeout      string
	fail             func(interceptedCall)
	wantCallSuccess  bool
	wantReconnect    bool
}

var upstreamFailures = []upstreamFailure{
	{name: "legacy 500", fail: answerStatus(http.StatusInternalServerError)},
	{name: "legacy 400", fail: answerStatus(http.StatusBadRequest)},
	{name: "legacy 429 with Retry-After", fail: answerRateLimited, wantCallSuccess: true},
	{
		name: "legacy 404 for an expired session", issuesSessionIDs: true,
		fail: answerStatus(http.StatusNotFound), wantCallSuccess: true,
	},
	{
		name: "legacy 400 to a stale session after a restart", issuesSessionIDs: true,
		fail: answerSessionRejected, wantCallSuccess: true,
	},
	{name: "legacy dropped connection", fail: answerDropped, wantReconnect: true},
	{name: "modern 500", modern: true, fail: answerStatus(http.StatusInternalServerError)},
	{name: "modern 400 with an RPC error", modern: true, fail: answerRPCErrorStatus},
	{name: "modern bare 400", modern: true, fail: answerStatus(http.StatusBadRequest), wantReconnect: true},
	{name: "modern unknown resultType", modern: true, fail: answerUnknownResultType},
	{name: "caller deadline before headers", toolTimeout: "50ms", fail: answerNothingUntilCallerGivesUp},
	{name: "caller deadline during the body", toolTimeout: "50ms", fail: answerPartlyUntilCallerGivesUp},
}

func TestDispatch_onlyAConnectionErrorReplacesTheConnection(t *testing.T) {
	for _, failure := range upstreamFailures {
		t.Run("shared/"+failure.name, func(t *testing.T) { checkSharedUpstreamFailure(t, failure) })
		t.Run("per_session/"+failure.name, func(t *testing.T) { checkPerSessionUpstreamFailure(t, failure) })
	}
}

func checkSharedUpstreamFailure(t *testing.T, failure upstreamFailure) {
	up := failingUpstream(t, failure)
	srv := serveUpstream(t, config.ServerConfig{
		Name: "svc", Transport: "http", URL: up.URL, ToolTimeout: failure.toolTimeout,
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
	sc := config.ServerConfig{Name: "svc", Transport: "http", URL: up.URL, ToolTimeout: failure.toolTimeout}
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

type recordedCall struct {
	name          string
	upstream      func(*testing.T) *mcptest.Server
	toolTimeout   string
	wantErrors    float64
	wantLastError string
}

var recordedCalls = []recordedCall{
	{name: "success", upstream: func(t *testing.T) *mcptest.Server {
		return mcptest.NewHTTP(t, mcptest.Upstream{Tools: pingTools, Methods: pongMethods})
	}},
	{name: "tool error", upstream: func(t *testing.T) *mcptest.Server {
		boom := mcptest.Reply{Result: map[string]any{
			"isError": true, "content": []map[string]any{{"type": "text", "text": "boom"}},
		}}
		methods := map[string]mcptest.Method{"tools/call": func(mcptest.Request) mcptest.Reply { return boom }}
		return mcptest.NewHTTP(t, mcptest.Upstream{Tools: pingTools, Methods: methods})
	}, wantErrors: 1, wantLastError: "tool returned error: boom"},
	{name: "connection error", upstream: func(t *testing.T) *mcptest.Server {
		return failingUpstream(t, upstreamFailure{fail: answerDropped})
	}, wantErrors: 1},
	{name: "caller timeout", upstream: func(t *testing.T) *mcptest.Server {
		return failingUpstream(t, upstreamFailure{fail: answerNothingUntilCallerGivesUp})
	}, toolTimeout: "50ms", wantErrors: 1},
}

func TestDispatch_recordsEachCallAndItsFailureInStatus(t *testing.T) {
	for _, tc := range recordedCalls {
		t.Run("shared/"+tc.name, func(t *testing.T) { checkRecordedCall(t, tc, config.SessionModeShared) })
		t.Run("per_session/"+tc.name, func(t *testing.T) { checkRecordedCall(t, tc, config.SessionModePerSession) })
	}
}

func checkRecordedCall(t *testing.T, tc recordedCall, mode config.SessionMode) {
	srv := serveUpstream(t, config.ServerConfig{
		Name: "svc", Transport: "http", URL: tc.upstream(t).URL, ToolTimeout: tc.toolTimeout, SessionMode: mode,
	})
	serve(t, srv, callTool("svc__ping", map[string]any{}))
	st := serverStatus(t, srv, "svc")
	if st["calls"] != float64(1) || st["errors"] != tc.wantErrors {
		t.Errorf("calls = %v, errors = %v, want 1 and %v", st["calls"], st["errors"], tc.wantErrors)
	}
	if lastCall, _ := st["last_call"].(string); !isRFC3339(lastCall) {
		t.Errorf("last_call = %v, want an RFC3339 time", st["last_call"])
	}
	if _, ok := st["avg_latency_ms"]; !ok {
		t.Error("status has no avg_latency_ms")
	}
	checkRecordedLastError(t, tc, st["last_error"])
}

func checkRecordedLastError(t *testing.T, tc recordedCall, lastError any) {
	t.Helper()
	switch {
	case tc.wantErrors == 0 && lastError != nil:
		t.Errorf("last_error = %v, want none", lastError)
	case tc.wantLastError != "" && lastError != tc.wantLastError:
		t.Errorf("last_error = %v, want %q", lastError, tc.wantLastError)
	case tc.wantErrors > 0 && lastError == nil:
		t.Error("status has no last_error")
	}
}

func isRFC3339(s string) bool {
	_, err := time.Parse(time.RFC3339, s)
	return err == nil
}

func serverStatus(t *testing.T, srv *server.Server, name string) map[string]any {
	t.Helper()
	text := toolResultText(t, serve(t, srv, callTool("config", map[string]any{"action": "status"})))
	var status struct {
		Servers map[string]map[string]any `json:"servers"`
	}
	if err := json.Unmarshal([]byte(text), &status); err != nil {
		t.Fatalf("status is not JSON: %v: %s", err, text)
	}
	st, ok := status.Servers[name]
	if !ok {
		t.Fatalf("status lists no server %q: %s", name, text)
	}
	return st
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
	srv := serveUpstream(t, config.ServerConfig{Name: "svc", Transport: "http", URL: up.URL})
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

func serveUpstream(t *testing.T, sc config.ServerConfig) *server.Server {
	t.Helper()
	srv, _ := newReconnectSrv(t)
	if err := srv.AddUpstream(t.Context(), sc); err != nil {
		t.Fatal(err)
	}
	return srv
}
