//go:build test

package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/server"
	"github.com/getfusi/mini/internal/testutil"
	"github.com/getfusi/mini/internal/transport"
)

// "Receivers MAY ignore cancellation notifications if the referenced request
// is unknown or processing has already completed."
// https://github.com/modelcontextprotocol/modelcontextprotocol/blob/459f1355af9ab1eec00bfa8124d10d4f1d0ab09c/docs/specification/2025-03-26/basic/utilities/cancellation.mdx#L33
func TestCancellation_NotificationAccepted(t *testing.T) {
	srv := newTestServer(t, server.Params{})
	msgs := serveAll(t, srv,
		notification("notifications/cancelled", map[string]any{
			"requestId": 999,
			"reason":    "user cancelled",
		}),
	)
	for _, m := range msgs {
		if m["id"] == nil {
			continue
		}
		if m["error"] != nil {
			t.Errorf("notifications/cancelled returned error: %v", m["error"])
		}
	}
}

// "Receivers SHOULD stop processing the cancelled request and free associated resources."
// https://github.com/modelcontextprotocol/modelcontextprotocol/blob/459f1355af9ab1eec00bfa8124d10d4f1d0ab09c/docs/specification/2025-03-26/basic/utilities/cancellation.mdx#L23
func TestCancellation_CancelsInFlightCall(t *testing.T) {
	srv := newTestServer(t, server.Params{})

	var callStarted sync.WaitGroup
	callStarted.Add(1)
	var callCtx context.Context
	srv.AddConnection(context.Background(), config.ServerConfig{Name: "s"}, newSlowBlockingConn(&callStarted, &callCtx))

	// A pipe sends the cancel only after the call registered; one buffer could cancel before registerInFlight.
	pr, pw := io.Pipe()
	ctx, ctxCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer ctxCancel()
	var out bytes.Buffer
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(ctx, pr, &out) }()

	pw.Write(buildServeInput([][]byte{slowCallReq(42)})) //nolint:errcheck

	if !waitTimeout(&callStarted, 3*time.Second) {
		pw.Close()
		t.Fatal("upstream call did not start within timeout")
	}

	pw.Write(notification("notifications/cancelled", map[string]any{"requestId": 42})) //nolint:errcheck
	pw.Close()

	testutil.WaitForReceive(t, callCtx.Done(), "notifications/cancelled to cancel the upstream call")
	<-serveErr
}

func TestCancellation_CancelsInFlightCall_OverHTTP(t *testing.T) {
	srv, ts := newHTTPTestServer(t, server.Params{})

	var callStarted sync.WaitGroup
	callStarted.Add(1)
	var callCtx context.Context
	srv.AddConnection(context.Background(), config.ServerConfig{Name: "s"}, newSlowBlockingConn(&callStarted, &callCtx))

	sessionID := initSession(t, ts)
	go drainMCPPost(mcpPostParams{T: t, HTTPServer: ts, Body: slowCallReq(42), SessionID: sessionID})

	if !waitTimeout(&callStarted, 3*time.Second) {
		t.Fatal("upstream call did not start within timeout")
	}

	drainMCPPost(
		mcpPostParams{
			T:          t,
			HTTPServer: ts,
			Body:       notification("notifications/cancelled", map[string]any{"requestId": 42}),
			SessionID:  sessionID,
		},
	)

	testutil.WaitForReceive(t, callCtx.Done(), "the HTTP cancellation to cancel the upstream call")
}

func TestCancellation_UnknownMethodReturnsError(t *testing.T) {
	srv := newTestServer(t, server.Params{})
	resp := serve(t, srv, rpc("unknown/method", nil))
	if resp["error"] == nil {
		t.Error("unknown method should return JSON-RPC error, got none")
	}
	errObj, _ := resp["error"].(map[string]any)
	if code, _ := errObj["code"].(float64); int(code) != transport.CodeMethodNotFound {
		t.Errorf("error code = %v, want %d", errObj["code"], transport.CodeMethodNotFound)
	}
}

func notification(method string, params any) []byte {
	p, _ := json.Marshal(params)
	msg := map[string]any{
		"jsonrpc": transport.JsonRPCVersion,
		"method":  method,
		"params":  json.RawMessage(p),
	}
	b, _ := json.Marshal(msg)
	return append(b, '\n')
}

func callToolWithID(id int, name string, args any) []byte {
	a, _ := json.Marshal(args)
	p, _ := json.Marshal(map[string]any{"name": name, "arguments": json.RawMessage(a)})
	msg := map[string]any{
		"jsonrpc": transport.JsonRPCVersion,
		"id":      id,
		"method":  "tools/call",
		"params":  json.RawMessage(p),
	}
	b, _ := json.Marshal(msg)
	return append(b, '\n')
}

func newSlowBlockingConn(callStarted *sync.WaitGroup, callCtx *context.Context) *blockingFakeConn {
	return &blockingFakeConn{
		tools: []transport.ToolDefinition{{
			Name:        "slow",
			Description: "slow tool",
			InputSchema: json.RawMessage(`{"type":"object"}`),
		}},
		onCall: func(ctx context.Context) {
			*callCtx = ctx
			callStarted.Done()
			<-ctx.Done()
		},
	}
}

func slowCallReq(id int) []byte {
	return callToolWithID(id, "s__slow", nil)
}

func waitTimeout(wg *sync.WaitGroup, d time.Duration) bool {
	ch := make(chan struct{})
	go func() { wg.Wait(); close(ch) }()
	select {
	case <-ch:
		return true
	case <-time.After(d):
		return false
	}
}

type blockingFakeConn struct {
	tools  []transport.ToolDefinition
	onCall func(ctx context.Context)
	mu     sync.Mutex
	closed bool
}

func (f *blockingFakeConn) Call(ctx context.Context, _ string, _ json.RawMessage) (json.RawMessage, error) {
	if f.onCall != nil {
		f.onCall(ctx)
	}
	return nil, ctx.Err()
}

func (f *blockingFakeConn) ListTools(_ context.Context) (transport.ToolList, error) {
	return transport.ToolList{Tools: f.tools}, nil
}

func (f *blockingFakeConn) Health(_ context.Context) error { return nil }

func (f *blockingFakeConn) Close() error {
	f.mu.Lock()
	f.closed = true
	f.mu.Unlock()
	return nil
}
