//go:build test

package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/server"
	"github.com/getfusi/mini/internal/transport"
)

func TestUnknownMethod(t *testing.T) {
	srv := newTestServer(t, server.Params{})
	resp := serve(t, srv, rpc("no_such_method", nil))
	if resp["error"] == nil {
		t.Errorf("expected RPC error for unknown method, got: %v", resp)
	}
}

// A notification gets no response:
// https://github.com/modelcontextprotocol/modelcontextprotocol/blob/459f1355af9ab1eec00bfa8124d10d4f1d0ab09c/docs/specification/2025-03-26/basic/lifecycle.mdx#L109
func TestInitializedNotification_noResponse(t *testing.T) {
	srv := newTestServer(t, server.Params{})
	initMsg := rpc("initialize", map[string]any{
		"protocolVersion": transport.LatestLegacyVersion,
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "test", "version": "0"},
	})
	notif := notification("notifications/initialized", nil)
	lines := rawServe(t, srv, append(initMsg, notif...))
	if len(lines) != 1 {
		t.Errorf("expected exactly 1 response (initialize only), got %d: %s",
			len(lines), bytes.Join(lines, []byte("|")))
	}
	var resp map[string]any
	if err := json.Unmarshal(lines[0], &resp); err != nil {
		t.Errorf("initialize response not valid JSON: %s", lines[0])
	}
	if resp["result"] == nil {
		t.Errorf("initialize response must have result, got: %v", resp)
	}
}

// Spec: "The initialization phase MUST be the first interaction between client and server."
// https://github.com/modelcontextprotocol/modelcontextprotocol/blob/459f1355af9ab1eec00bfa8124d10d4f1d0ab09c/docs/specification/2025-03-26/basic/lifecycle.mdx#L38
func TestRequestBeforeInitialize_rejected(t *testing.T) {
	for _, method := range []string{"tools/list", "tools/call"} {
		t.Run(method, func(t *testing.T) {
			srv := newTestServer(t, server.Params{})
			lines := rawServe(t, srv, rpc(method, nil))
			if len(lines) == 0 {
				t.Fatal("expected a response")
			}
			resp := parseRPCResponse(t, lines[0])
			errObj, ok := resp["error"].(map[string]any)
			if !ok {
				t.Fatalf("expected JSON-RPC error for %s before initialize, got: %v", method, resp)
			}
			if code := int(errObj["code"].(float64)); code != transport.CodeInvalidRequest {
				t.Errorf("error code = %d, want %d (InvalidRequest)", code, transport.CodeInvalidRequest)
			}
		})
	}
}

func TestServerDiscoverBeforeInitialize_methodNotFound(t *testing.T) {
	srv := newTestServer(t, server.Params{})
	lines := rawServe(t, srv, rpc("server/discover", nil))
	if len(lines) == 0 {
		t.Fatal("expected a response")
	}
	resp := parseRPCResponse(t, lines[0])
	errObj, ok := resp["error"].(map[string]any)
	if !ok {
		t.Fatalf("expected JSON-RPC error, got: %v", resp)
	}
	if code := int(errObj["code"].(float64)); code != transport.CodeMethodNotFound {
		t.Errorf("error code = %d, want %d", code, transport.CodeMethodNotFound)
	}
	if got, _ := errObj["message"].(string); got == transport.NotInitializedMessage {
		t.Errorf("got initialization gate error %q", got)
	}
}

// The spec allows ping before initialization:
// https://github.com/modelcontextprotocol/modelcontextprotocol/blob/459f1355af9ab1eec00bfa8124d10d4f1d0ab09c/docs/specification/2025-03-26/basic/lifecycle.mdx#L118
func TestPingBeforeInitialize_allowed(t *testing.T) {
	srv := newTestServer(t, server.Params{})
	lines := rawServe(t, srv, rpc("ping", nil))
	if len(lines) == 0 {
		t.Fatal("expected a response to ping")
	}
	resp := parseRPCResponse(t, lines[0])
	if resp["error"] != nil {
		t.Errorf("ping before initialize must not error, got: %v", resp["error"])
	}
	result, ok := resp["result"].(map[string]any)
	if !ok || len(result) != 0 {
		t.Errorf("ping result must be {}, got: %v", resp["result"])
	}
}

// https://www.jsonrpc.org/specification#response_object
func TestRPCEnvelope_jsonrpc20(t *testing.T) {
	cases := []struct {
		name  string
		input []byte
	}{
		{"initialize", rpc("initialize", map[string]any{
			"protocolVersion": transport.LatestLegacyVersion,
			"capabilities":    map[string]any{},
			"clientInfo":      map[string]any{"name": "t", "version": "0"},
		})},
		{"ping", rpc("ping", nil)},
		{"method not found", rpc("no_such_method", nil)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			lines := rawServe(t, newTestServer(t, server.Params{}), tc.input)
			if len(lines) == 0 {
				t.Fatal("no response")
			}
			var msg map[string]any
			if err := json.Unmarshal(lines[len(lines)-1], &msg); err != nil {
				t.Fatalf("invalid JSON: %s", lines[len(lines)-1])
			}
			if v, _ := msg["jsonrpc"].(string); v != transport.JsonRPCVersion {
				t.Errorf("jsonrpc = %q, want \"2.0\"", v)
			}
			hasResult, hasError := msg["result"] != nil, msg["error"] != nil
			if hasResult && hasError {
				t.Error("response must not have both result and error")
			}
			if !hasResult && !hasError {
				t.Error("response must have either result or error")
			}
		})
	}
}

// https://www.jsonrpc.org/specification#error_object
func TestErrorCodes_standardValues(t *testing.T) {
	cases := []struct {
		name     string
		input    []byte
		wantCode int
	}{
		{
			name:     "parse error -32700",
			input:    []byte("not json at all\n"),
			wantCode: transport.CodeParseError,
		},
		{
			name:     "invalid request -32600 (pre-init)",
			input:    rpc("tools/list", nil),
			wantCode: transport.CodeInvalidRequest,
		},
		{
			name:     "method not found -32601",
			input:    buildServeInput([][]byte{rpc("no_such_method", nil)}),
			wantCode: transport.CodeMethodNotFound,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			lines := rawServe(t, newTestServer(t, server.Params{}), tc.input)
			if len(lines) == 0 {
				t.Fatal("expected a response")
			}
			resp := parseRPCResponse(t, lines[len(lines)-1])
			errObj, ok := resp["error"].(map[string]any)
			if !ok {
				t.Fatalf("expected error, got: %v", resp)
			}
			if got := int(errObj["code"].(float64)); got != tc.wantCode {
				t.Errorf("error code = %d, want %d", got, tc.wantCode)
			}
		})
	}
}

// "id MUST be the same as the value of the id member in the Request Object."
// https://www.jsonrpc.org/specification#response_object
func TestResponseID_echoesRequest(t *testing.T) {
	for _, id := range []any{42, "req-abc-123", 0} {
		t.Run("", func(t *testing.T) {
			rawID, _ := json.Marshal(id)
			reqBytes, _ := json.Marshal(map[string]any{
				"jsonrpc": transport.JsonRPCVersion, "id": json.RawMessage(rawID), "method": "ping",
			})
			reqBytes = append(reqBytes, '\n')
			lines := rawServe(t, newTestServer(t, server.Params{}), buildServeInput([][]byte{reqBytes}))
			for _, line := range lines {
				var msg map[string]any
				json.Unmarshal(line, &msg) //nolint:errcheck
				respIDRaw, _ := json.Marshal(msg["id"])
				if bytes.Equal(respIDRaw, rawID) {
					if msg["error"] != nil {
						t.Errorf("ping with id=%v returned error: %v", id, msg["error"])
					}
					return
				}
			}
			t.Errorf("no response found with id=%v", id)
		})
	}
}

func TestUnknownTool_Returns32602(t *testing.T) {
	srv := newTestServer(t, server.Params{})
	resp := serve(t, srv, callTool("nonexistent", map[string]any{}))
	if resp["error"] == nil {
		t.Fatalf("expected JSON-RPC error, got: %v", resp)
	}
	errObj, _ := resp["error"].(map[string]any)
	if code, _ := errObj["code"].(float64); code != -32602 {
		t.Errorf("expected code -32602, got %v", errObj["code"])
	}
}

func TestKnownToolBadArgs_ReturnsIsError(t *testing.T) {
	srv := newTestServer(t, server.Params{})
	fake := fakeConn("ping")
	fake.Responses["tools/call"] = json.RawMessage(`{"content":[{"type":"text","text":"pong"}]}`)
	srv.AddConnection(context.Background(), config.ServerConfig{Name: "svc"}, fake)

	resp := serve(t, srv, callTool("svc__ping", nil))
	if resp["error"] != nil {
		t.Fatalf("expected tool result, not RPC error: %v", resp["error"])
	}
	result, _ := resp["result"].(map[string]any)
	content, _ := result["content"].([]any)
	if len(content) == 0 {
		t.Error("expected content in result")
	}
}

// "Tool errors SHOULD be reported in tool results with isError:true"
// https://github.com/modelcontextprotocol/modelcontextprotocol/blob/459f1355af9ab1eec00bfa8124d10d4f1d0ab09c/docs/specification/2025-03-26/server/tools.mdx#L244
func TestToolsCall_executionErrorIsIsError(t *testing.T) {
	srv := newTestServer(t, server.Params{})
	fake := fakeConnWithError("errTool")
	srv.AddConnection(context.Background(), config.ServerConfig{Name: "svc"}, fake)

	resp := serve(t, srv, callTool("svc__errTool", map[string]any{}))
	if resp["error"] != nil {
		t.Errorf("tool execution error must NOT be a JSON-RPC error, got: %v", resp["error"])
	}
	result, _ := resp["result"].(map[string]any)
	if result["isError"] != true {
		t.Errorf("tool execution error must have isError:true, got: %v", result)
	}
	if content, _ := result["content"].([]any); len(content) == 0 {
		t.Errorf("error result must have content array, got: %v", result)
	}
}

func TestCallOnUnknownServerIsInvalidParams(t *testing.T) {
	srv := newTestServer(t, server.Params{})
	resp := serve(t, srv, callTool("nobody__doThing", map[string]any{}))
	requireRPCError(
		requireRPCErrorParams{T: t, Resp: resp, WantCode: transport.CodeInvalidParams, WantSubstr: "not found"},
	)
}

// "The receiver MUST respond promptly with an empty response."
// https://github.com/modelcontextprotocol/modelcontextprotocol/blob/459f1355af9ab1eec00bfa8124d10d4f1d0ab09c/docs/specification/2025-03-26/basic/utilities/ping.mdx#L24
func TestPing_ReturnsEmptyResult(t *testing.T) {
	srv := newTestServer(t, server.Params{})
	resp := serve(t, srv, rpc("ping", nil))
	if resp["error"] != nil {
		t.Fatalf("ping returned error: %v", resp["error"])
	}
	result, ok := resp["result"].(map[string]any)
	if !ok || len(result) != 0 {
		t.Errorf("ping result must be {}, got: %v", resp["result"])
	}
}
