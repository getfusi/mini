//go:build test

package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/mcptest"
	"github.com/getfusi/mini/internal/server"
	"github.com/getfusi/mini/internal/transport"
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
	srv := serveSharedUpstream(t, config.ServerConfig{
		Name: "svc", Transport: "http", URL: up.URL, ToolTimeout: failure.toolTimeout,
	})
	before := connectionsOpened(up)
	assertCallSuccess(assertCallSuccessParams{
		T: t, Server: srv, ServerName: "svc", ToolName: "ping",
		WantSuccess: failure.wantCallSuccess,
	})
	if got := srv.IsReconnecting("svc"); got != failure.wantReconnect {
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
	srv := serveSharedUpstream(t, config.ServerConfig{Name: "svc", Transport: "http", URL: up.URL})
	return func() string {
		text := toolResultText(t, serve(t, srv, callTool("svc__ping", map[string]any{})))
		if srv.IsReconnecting("svc") {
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

func serveSharedUpstream(t *testing.T, sc config.ServerConfig) *server.Server {
	t.Helper()
	srv, _ := newReconnectSrv(t)
	if err := srv.AddUpstream(t.Context(), sc); err != nil {
		t.Fatal(err)
	}
	return srv
}

func failingUpstream(t *testing.T, failure upstreamFailure) *mcptest.Server {
	t.Helper()
	var answered atomic.Bool
	var sessions atomic.Int64
	intercept := func(w http.ResponseWriter, r *http.Request) bool {
		method, id := peekRPCRequest(t, r)
		if method == "initialize" && failure.issuesSessionIDs {
			w.Header().Set("Mcp-Session-Id", fmt.Sprintf("session-%d", sessions.Add(1)))
		}
		if method != "tools/call" || (answered.Swap(true) && !failure.failEveryCall) {
			return false
		}
		failure.fail(interceptedCall{T: t, W: w, R: r, ID: id})
		return true
	}
	upstream := mcptest.Upstream{Tools: pingTools, Methods: pongMethods, Intercept: intercept}
	if failure.modern {
		upstream.Methods = modernPongMethods
	}
	return mcptest.NewHTTP(t, upstream)
}

var modernPongMethods = map[string]mcptest.Method{
	"server/discover": func(mcptest.Request) mcptest.Reply {
		return mcptest.Reply{Result: transport.DiscoverResult{
			ResultType: "complete", SupportedVersions: transport.ModernVersions, CacheScope: "private",
		}}
	},
	"tools/list": func(mcptest.Request) mcptest.Reply {
		return mcptest.Reply{Result: map[string]any{
			"resultType": "complete", "ttlMs": 0, "cacheScope": "private",
			"tools": []transport.ToolDefinition{{Name: "ping", InputSchema: json.RawMessage(`{"type":"object"}`)}},
		}}
	},
	"tools/call": pongMethods["tools/call"],
}

func peekRPCRequest(t *testing.T, r *http.Request) (string, json.RawMessage) {
	t.Helper()
	body, err := io.ReadAll(r.Body)
	if err != nil {
		t.Errorf("read upstream request: %v", err)
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	var request struct {
		Method string          `json:"method"`
		ID     json.RawMessage `json:"id"`
	}
	if err := json.Unmarshal(body, &request); err != nil {
		t.Errorf("decode upstream request %q: %v", body, err)
	}
	return request.Method, request.ID
}

func connectionsOpened(up *mcptest.Server) int64 {
	return int64(up.Count("server/discover"))
}

type interceptedCall struct {
	T  *testing.T
	W  http.ResponseWriter
	R  *http.Request
	ID json.RawMessage
}

func answerStatus(status int) func(interceptedCall) {
	return func(c interceptedCall) { http.Error(c.W, "upstream failed", status) }
}

func answerRateLimited(c interceptedCall) {
	c.W.Header().Set("Retry-After", "0")
	http.Error(c.W, "slow down", http.StatusTooManyRequests)
}

func answerDropped(c interceptedCall) { dropConn(c.T, c.W) }

func answerSessionRejected(c interceptedCall) {
	c.W.Header().Set("Content-Type", "application/json")
	c.W.WriteHeader(http.StatusBadRequest)
	writeJSON(c.T, c.W, map[string]any{
		"jsonrpc": transport.JsonRPCVersion, "id": nil,
		"error": map[string]any{"code": -32000, "message": "Bad Request: No valid session ID provided"},
	})
}

func answerRPCErrorStatus(c interceptedCall) {
	c.W.Header().Set("Content-Type", "application/json")
	c.W.WriteHeader(http.StatusBadRequest)
	writeJSON(c.T, c.W, map[string]any{
		"jsonrpc": transport.JsonRPCVersion, "id": c.ID,
		"error": map[string]any{"code": transport.CodeInvalidParams, "message": "bad args"},
	})
}

func answerUnknownResultType(c interceptedCall) {
	c.W.Header().Set("Content-Type", "application/json")
	writeJSON(c.T, c.W, map[string]any{
		"jsonrpc": transport.JsonRPCVersion, "id": c.ID, "result": map[string]any{"resultType": "teleport"},
	})
}

func answerNothingUntilCallerGivesUp(c interceptedCall) { <-c.R.Context().Done() }

func answerPartlyUntilCallerGivesUp(c interceptedCall) {
	c.W.Header().Set("Content-Type", "application/json")
	c.W.WriteHeader(http.StatusOK)
	if _, err := c.W.Write([]byte(`{"jsonrpc":"2.0",`)); err != nil {
		c.T.Errorf("write partial body: %v", err)
	}
	if err := http.NewResponseController(c.W).Flush(); err != nil {
		c.T.Errorf("flush partial body: %v", err)
	}
	<-c.R.Context().Done()
}

func writeJSON(t *testing.T, w io.Writer, v any) {
	t.Helper()
	if err := json.NewEncoder(w).Encode(v); err != nil {
		t.Errorf("write upstream fail: %v", err)
	}
}
