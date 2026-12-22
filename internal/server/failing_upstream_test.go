//go:build test

package server_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/getfusi/mini/internal/mcptest"
	"github.com/getfusi/mini/internal/transport"
)

var (
	pongResult  = mcptest.Reply{Result: map[string]any{"content": []map[string]any{{"type": "text", "text": "pong"}}}}
	pongMethods = map[string]mcptest.Method{"tools/call": func(mcptest.Request) mcptest.Reply { return pongResult }}
)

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

func answerUnauthorized(c interceptedCall) {
	c.W.Header().Set("WWW-Authenticate", fmt.Sprintf("Bearer error_description=%q", upstreamsOwnWords))
	c.W.WriteHeader(http.StatusUnauthorized)
}

func answerMalformedHeader(c interceptedCall) {
	conn, _, err := http.NewResponseController(c.W).Hijack()
	if err != nil {
		c.T.Errorf("hijack: %v", err)
		return
	}
	defer conn.Close()
	fmt.Fprintf(conn, "HTTP/1.1 200 OK\r\n%s\r\n\r\n", upstreamsOwnWords)
}

func answerSessionRejected(c interceptedCall) {
	c.W.Header().Set("Content-Type", "application/json")
	c.W.WriteHeader(http.StatusBadRequest)
	answerJSON(c.T, c.W, map[string]any{
		"jsonrpc": transport.JsonRPCVersion, "id": nil,
		"error": map[string]any{"code": -32000, "message": "Bad Request: No valid session ID provided"},
	})
}

func answerRPCErrorStatus(c interceptedCall) {
	c.W.Header().Set("Content-Type", "application/json")
	c.W.WriteHeader(http.StatusBadRequest)
	answerJSON(c.T, c.W, map[string]any{
		"jsonrpc": transport.JsonRPCVersion, "id": c.ID,
		"error": map[string]any{"code": transport.CodeInvalidParams, "message": "bad args"},
	})
}

func answerUnknownResultType(c interceptedCall) {
	c.W.Header().Set("Content-Type", "application/json")
	answerJSON(c.T, c.W, map[string]any{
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

func answerJSON(t *testing.T, w io.Writer, v any) {
	t.Helper()
	if err := json.NewEncoder(w).Encode(v); err != nil {
		t.Errorf("write upstream fail: %v", err)
	}
}
