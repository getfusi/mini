//go:build integration

package integration_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
	"github.com/getfusi/mini/internal/mcptest"
	"github.com/getfusi/mini/internal/transport"
)

func TestIntegrationCancellation_legacyHTTPCall_reachesTheUpstream(t *testing.T) {
	for _, timeout := range []string{"0", "200ms"} {
		t.Run("tool_timeout="+timeout, func(t *testing.T) { checkLegacyCancellation(t, timeout) })
	}
}

func checkLegacyCancellation(t *testing.T, timeout string) {
	calls, notices := make(chan json.RawMessage, 1), make(chan json.RawMessage, 1)
	srv := cancellationUpstream(t, calls, notices)
	cfg := t.TempDir()
	configtest.WriteServer(
		t,
		cfg,
		config.ServerConfig{Name: "svc", Transport: "sse", URL: srv.URL, ToolTimeout: timeout},
	)
	client := startServer(t, cfg)
	result := make(chan bool, 1)
	go func() { _, isErr := client.execToolAllowError("svc", "get_item", nil); result <- isErr }()
	upstreamID := awaitCancellationID(t, calls)
	if timeout == "0" {
		client.sendNotification(transport.NotificationCancelled, map[string]any{"requestId": client.nextID.Load()})
	}
	if noticeID := awaitCancellationID(t, notices); string(noticeID) != string(upstreamID) {
		t.Fatalf("cancellation targets %s, want upstream request %s", noticeID, upstreamID)
	}
	select {
	case isErr := <-result:
		if !isErr {
			t.Fatal("abandoned tool call succeeded")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("cancelled call did not finish")
	}
	if _, isErr := client.execToolAllowError("svc", "get_item", nil); isErr {
		t.Fatal("subsequent tool call failed after cancellation")
	}
}

func cancellationUpstream(t *testing.T, calls, notices chan<- json.RawMessage) *mcptest.Server {
	t.Helper()
	var callCount atomic.Int64
	return mcptest.NewHTTP(t, mcptest.Upstream{
		Tools: []mcptest.Tool{{Name: "get_item", Description: "test tool"}},
		Methods: map[string]mcptest.Method{"tools/call": func(mcptest.Request) mcptest.Reply {
			return mcptest.Reply{Result: map[string]any{"content": []map[string]any{{"type": "text", "text": "{}"}}}}
		}},
		Intercept: func(w http.ResponseWriter, r *http.Request) bool {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Error(err)
				return false
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
			var req struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
				Params json.RawMessage `json:"params"`
			}
			_ = json.Unmarshal(body, &req)
			switch {
			case req.Method == transport.NotificationCancelled:
				var params transport.CancelledParams
				if err := json.Unmarshal(req.Params, &params); err != nil {
					t.Error(err)
				}
				notices <- params.RequestID
				w.WriteHeader(http.StatusAccepted)
				return true
			case req.Method == "tools/call" && callCount.Add(1) == 1:
				calls <- req.ID
				<-r.Context().Done()
				return true
			}
			return false
		},
	})
}

func awaitCancellationID(t *testing.T, ids <-chan json.RawMessage) json.RawMessage {
	t.Helper()
	select {
	case id := <-ids:
		return id
	case <-time.After(3 * time.Second):
		t.Fatal("upstream did not receive the expected call or cancellation")
		return nil
	}
}
