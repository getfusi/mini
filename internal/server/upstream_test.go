//go:build test

package server_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/server"
	"github.com/getfusi/mini/internal/transport"
)

func TestUpstream_connectionErrorReturnsEnvelope(t *testing.T) {
	srv := newTestServer(t, server.Params{})
	fake := fakeToolConn("ping")
	srv.AddConnection(context.Background(), config.ServerConfig{Name: "svc"}, fake)
	fake.Err = &transport.ConnectionError{Err: errors.New("broken pipe")}

	resp := serve(t, srv, callTool("svc__ping", map[string]any{}))
	requireToolError(t, resp, "")
	if resp["error"] != nil {
		t.Errorf("connection error should not become RPC error, got: %v", resp["error"])
	}
}

func TestUpstream_allCallsFail_discoverStillWorks(t *testing.T) {
	srv := newTestServer(t, server.Params{})
	ctx := context.Background()
	fake := &transport.FakeConnection{
		Tools: []transport.ToolDefinition{
			{Name: "write", Description: "write file", InputSchema: json.RawMessage(`{}`)},
			{Name: "read", Description: "read file", InputSchema: json.RawMessage(`{}`)},
		},
		Responses: map[string]json.RawMessage{},
	}
	srv.AddConnection(ctx, config.ServerConfig{Name: "fs"}, fake)
	fake.Err = &transport.ConnectionError{Err: errors.New("subprocess crashed")}

	resp := serve(t, srv, rpc("tools/list", nil))
	text := toolListJSON(t, resp)
	var tools []any
	if err := json.Unmarshal([]byte(text), &tools); err != nil {
		t.Fatalf("expected JSON array from list, got: %s", text)
	}
	if len(tools) != 4 {
		t.Errorf(
			"expected two upstream tools and two builtins in discovery even when upstream is down, got %d",
			len(tools),
		)
	}
}

func TestHTTPUpstream_timeoutReturnsGracefulError(t *testing.T) {
	srv := newSlowServer(t, 200*time.Millisecond, "50ms")

	resp := serve(t, srv, callTool("svc__slowOp", map[string]any{}))
	requireToolError(t, resp, "")
}

func TestUpstream_concurrentCalls_noPanic(t *testing.T) {
	srv := newTestServer(t, server.Params{})
	srv.AddConnection(context.Background(), config.ServerConfig{Name: "svc"}, fakeWorkConn())
	const n = 20
	var wg sync.WaitGroup
	errs := make(chan string, n)
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp := serve(t, srv, callTool("svc__work", map[string]any{}))
			if resp["error"] != nil {
				errs <- "rpc error: " + mustMarshal(resp["error"])
			}
		}()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Errorf("unexpected RPC error in concurrent call: %s", e)
	}
}

func TestUpstream_toolReturnsIsError_gracefulEnvelope(t *testing.T) {
	srv := newTestServer(t, server.Params{})
	ctx := context.Background()
	fake := &transport.FakeConnection{
		Tools: []transport.ToolDefinition{{Name: "op", InputSchema: json.RawMessage(`{}`)}},
		Responses: map[string]json.RawMessage{
			"tools/call": json.RawMessage(
				`{"content":[{"type":"text","text":"not found: resource XYZ"}],"isError":true}`,
			),
		},
	}
	srv.AddConnection(ctx, config.ServerConfig{Name: "svc"}, fake)

	resp := serve(t, srv, callTool("svc__op", map[string]any{}))

	requireToolError(t, resp, "not found: resource XYZ")
}

func TestHTTPUpstream_429_returnsError(t *testing.T) {
	srv := newTestServer(t, server.Params{})
	fake := &transport.FakeConnection{
		Tools: []transport.ToolDefinition{{Name: "search", InputSchema: json.RawMessage(`{}`)}},
	}
	srv.AddConnection(context.Background(), config.ServerConfig{Name: "api"}, fake)
	fake.Err = errors.New("http tools/call: status 429: rate limited — try again in 60s")
	resp := serve(t, srv, callTool("api__search", map[string]any{}))
	text := toolResultText(t, resp)
	var env map[string]any
	if err := json.Unmarshal([]byte(text), &env); err != nil {
		t.Fatalf("expected JSON envelope for rate limit error, got: %s", text)
	}
	if env["error"] == nil {
		t.Errorf("expected ok=false for rate limit error, got: %v", env)
	}
}

func TestUpstream_malformedJSONResponse_gracefulError(t *testing.T) {
	srv := newTestServer(t, server.Params{})
	ctx := context.Background()
	fake := &transport.FakeConnection{
		Tools: []transport.ToolDefinition{{Name: "op", InputSchema: json.RawMessage(`{}`)}},
		Responses: map[string]json.RawMessage{
			// the text isn't JSON, so mini treats it as a string
			"tools/call": json.RawMessage(
				`{"content":[{"type":"text","text":"<html>error page</html>"}],"isError":false}`,
			),
		},
	}
	srv.AddConnection(ctx, config.ServerConfig{Name: "svc"}, fake)

	resp := serve(t, srv, callTool("svc__op", map[string]any{}))

	if resp["result"] == nil && resp["error"] == nil {
		t.Error("expected either result or error in response")
	}
}

func TestUpstream_oneFailsOthersWork(t *testing.T) {
	srv := newTestServer(t, server.Params{})
	ctx := context.Background()
	goodFake := &transport.FakeConnection{
		Tools: []transport.ToolDefinition{{Name: "ping", Description: "ping", InputSchema: json.RawMessage(`{}`)}},
		Responses: map[string]json.RawMessage{
			"tools/call": json.RawMessage(`{"content":[{"type":"text","text":"pong"}]}`),
		},
	}
	badFake := fakeToolConn("fail")
	srv.AddConnection(ctx, config.ServerConfig{Name: "good"}, goodFake)
	srv.AddConnection(ctx, config.ServerConfig{Name: "bad"}, badFake)
	badFake.Err = errors.New("bad upstream is dead")
	badEnv := parseEnvelope(t, toolResultText(t, serve(t, srv, callTool("bad__fail", map[string]any{}))))
	if badEnv["error"] == nil {
		t.Errorf("expected ok=false for bad upstream, got: %v", badEnv)
	}
	good := serve(t, srv, callTool("good__ping", nil))
	if text := toolResultText(t, good); text != "pong" {
		t.Errorf("healthy upstream result = %q, want pong", text)
	}
}

func TestUpstream_toolTimeoutEndsTheCallAndNamesTheSetting(t *testing.T) {
	srv := newTestServer(t, server.Params{})
	slow := &slowConnection{
		tools: []transport.ToolDefinition{{Name: "op", InputSchema: json.RawMessage(`{}`)}},
		delay: 5 * time.Second,
	}
	srv.AddConnection(context.Background(), config.ServerConfig{Name: "svc", ToolTimeout: "50ms"}, slow)
	start := time.Now()
	resp := serve(t, srv, callTool("svc__op", map[string]any{}))
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("tool call with 50ms timeout took too long: %v", elapsed)
	}
	env := parseEnvelope(t, toolResultText(t, resp))
	want := "svc's op didn't finish within tool_timeout (50ms); raise tool_timeout in "
	if msg, _ := env["message"].(string); !strings.HasPrefix(msg, want) {
		t.Errorf("timed-out call answered %v, want a message starting %q", env, want)
	}
}

func fakeToolConn(name string) *transport.FakeConnection {
	return &transport.FakeConnection{
		Tools:     []transport.ToolDefinition{{Name: name, Description: name, InputSchema: json.RawMessage(`{}`)}},
		Responses: map[string]json.RawMessage{},
	}
}

func newSlowServer(t *testing.T, delay time.Duration, timeout string) *server.Server {
	t.Helper()
	srv := newTestServer(t, server.Params{})
	slow := &slowConnection{
		tools: []transport.ToolDefinition{{Name: "slowOp", InputSchema: json.RawMessage(`{}`)}},
		delay: delay,
	}
	srv.AddConnection(context.Background(), config.ServerConfig{Name: "svc", ToolTimeout: timeout}, slow)
	return srv
}

type slowConnection struct {
	tools []transport.ToolDefinition
	delay time.Duration
}

func (c *slowConnection) Call(ctx context.Context, method string, _ json.RawMessage) (json.RawMessage, error) {
	select {
	case <-time.After(c.delay):
		return json.RawMessage(`{"content":[{"type":"text","text":"{}"}]}`), nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (c *slowConnection) ListTools(_ context.Context) (transport.ToolList, error) {
	return transport.ToolList{Tools: c.tools}, nil
}

func (c *slowConnection) Close() error { return nil }

func fakeWorkConn() *transport.FakeConnection {
	return &transport.FakeConnection{
		Tools: []transport.ToolDefinition{
			{Name: "work", Description: "do work", InputSchema: json.RawMessage(`{}`)},
		},
		Responses: map[string]json.RawMessage{
			"tools/call": json.RawMessage(`{"content":[{"type":"text","text":"{}"}]}`),
		},
	}
}

func mustMarshal(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
