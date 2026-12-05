//go:build integration

package integration_test

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestIntegrationConcurrency_20SequentialCalls(t *testing.T) {
	t.Parallel()
	client := quickServer(t, map[string]string{"get_item": `{"id":1,"name":"ok"}`})

	for i := range 20 {
		e := client.execResult("svc", "get_item", nil)
		if e.IsError {
			t.Errorf("call %d returned ok=false: %+v", i+1, e)
		}
	}
}

func TestIntegrationConcurrency_100RapidSequential(t *testing.T) {
	t.Parallel()
	client := quickServer(t, map[string]string{"get_item": `{"id":1}`})
	for i := range 100 {
		if client.execResult("svc", "get_item", nil).IsError {
			t.Errorf("call %d failed", i+1)
		}
	}
}

func TestIntegrationConcurrency_20ParallelClients(t *testing.T) {
	t.Parallel()
	dir := mockFixtureDir(t, map[string]string{"get_item": `{"id":1}`})
	cfg := t.TempDir()
	writeFakeServer(t, cfg, fakeServerParams{ServerName: "svc", Fixtures: dir})

	const n = 20
	clients := make([]*mcpClient, n)
	for i := range clients {
		clients[i] = startServer(t, cfg)
	}

	results := make(chan bool, n)
	for _, c := range clients {
		c := c
		go func() { results <- !c.execResult("svc", "get_item", nil).IsError }()
	}
	for range clients {
		if !<-results {
			t.Error("parallel client returned ok=false")
		}
	}
}

func TestIntegrationConcurrency_parallelHTTPUpstream(t *testing.T) {
	t.Parallel()
	f := newFakeHTTPMCP(t, nil)
	cfg := t.TempDir()
	writeHTTPServer(t, cfg, httpServerParams{ServerName: "svc", URL: f.srv.URL})

	const n = 10
	clients := make([]*mcpClient, n)
	for i := range clients {
		clients[i] = startServer(t, cfg)
	}

	results := make(chan bool, n)
	for _, c := range clients {
		c := c
		go func() { results <- !c.execResult("svc", "get_item", nil).IsError }()
	}
	for range clients {
		if !<-results {
			t.Error("parallel HTTP client returned ok=false")
		}
	}
}

func countRejected(client *mcpClient, n int) int {
	results := make(chan bool, n)
	for range n {
		go func() {
			// Use AllowError path to avoid t.Fatalf in goroutines (would deadlock the channel).
			_, isErr := client.execToolAllowError("svc", "get_item", nil)
			results <- isErr
		}()
	}
	var count int
	for range n {
		if <-results {
			count++
		}
	}
	return count
}

func TestIntegrationConcurrency_MaxPendingRequests(t *testing.T) {
	t.Parallel()
	dir := mockFixtureDir(t, map[string]string{"get_item": `{"id":1}`})
	cfg := t.TempDir()
	faultJSON := `{"tool":"get_item","method":"tools/call","type":"delay","delay_ms":2000}`
	writeFaultServer(t, faultServerParams{
		ConfigDir:          cfg,
		ServerName:         "svc",
		Fixtures:           dir,
		FaultJSON:          faultJSON,
		MaxPendingRequests: 2,
	})
	client := startServer(t, cfg)
	if countRejected(client, 10) == 0 {
		t.Error("expected at least one request to be rejected with max_pending_requests: 2")
	}
}

func TestIntegrationConcurrency_parallel(t *testing.T) {
	t.Parallel()
	dir := mockFixtureDir(t, map[string]string{"get_item": `{"id":1}`})
	cfg := t.TempDir()
	writeFakeServer(t, cfg, fakeServerParams{ServerName: "svc", Fixtures: dir})

	const n = 5
	clients := make([]*mcpClient, n)
	for i := range clients {
		clients[i] = startServer(t, cfg)
	}

	results := make(chan bool, n)
	for _, c := range clients {
		c := c
		go func() { results <- !c.execResult("svc", "get_item", nil).IsError }()
	}
	for range clients {
		if !<-results {
			t.Error("parallel client call returned ok=false")
		}
	}
}

func runNParallelExecs(client *mcpClient, n int) []bool {
	results := make(chan bool, n)
	for range n {
		go func() { results <- !client.execResult("svc", "get_item", nil).IsError }()
	}
	oks := make([]bool, n)
	for i := range n {
		oks[i] = <-results
	}
	return oks
}

// inFlight holds each call at the upstream until n have arrived, so the test sees whether mini sends
// calls on together without timing them: a slow, loaded runner stretches durations, not overlap.
type inFlight struct {
	n   int
	mu  sync.Mutex
	now int
	all chan struct{}
}

func newInFlight(n int) *inFlight {
	return &inFlight{n: n, all: make(chan struct{})}
}

func (f *inFlight) hold(int) (int, []byte) {
	f.mu.Lock()
	f.now++
	if f.now == f.n {
		close(f.all)
	}
	f.mu.Unlock()
	select {
	case <-f.all:
	case <-time.After(5 * time.Second):
	}
	f.mu.Lock()
	f.now--
	f.mu.Unlock()
	return 0, nil
}

func (f *inFlight) allArrivedTogether() bool {
	select {
	case <-f.all:
		return true
	default:
		return false
	}
}

func TestIntegrationConcurrency_pipelinedRequests(t *testing.T) {
	t.Parallel()
	const n = 3
	upstream := newInFlight(n)
	f := newFakeHTTPMCP(t, upstream.hold)
	cfg := t.TempDir()
	writeHTTPServer(t, cfg, httpServerParams{ServerName: "svc", URL: f.srv.URL})
	oks := runNParallelExecs(startServer(t, cfg), n)
	for _, ok := range oks {
		if !ok {
			t.Error("pipelined request failed")
		}
	}
	if !upstream.allArrivedTogether() {
		t.Errorf("the upstream never had all %d calls in flight at once; mini sent them one at a time", n)
	}
}

func assertSessionIsolation(t *testing.T, cfg string, existing *mcpClient) {
	t.Helper()
	b2, _ := json.Marshal(existing.execResult("svc", "get_item", nil).Data)
	if !strings.Contains(string(b2), "secret") {
		t.Error("existing session should not be affected by persisted projection")
	}
	c3 := startServer(t, cfg)
	b3, _ := json.Marshal(c3.execResult("svc", "get_item", nil).Data)
	if strings.Contains(string(b3), "secret") {
		t.Error("new session should apply persisted projection")
	}
}

func TestIntegrationConcurrency_twoClientsSessionIsolation(t *testing.T) {
	t.Parallel()
	dir := mockFixtureDir(t, map[string]string{"get_item": `{"id":1,"secret":"hidden"}`})
	cfg := t.TempDir()
	writeFakeServer(t, cfg, fakeServerParams{ServerName: "svc", Fixtures: dir})
	c1 := startServer(t, cfg)
	c2 := startServer(t, cfg)
	b2, _ := json.Marshal(c2.execResult("svc", "get_item", nil).Data)
	if !strings.Contains(string(b2), "secret") {
		t.Fatal("c2 should see secret before any projection")
	}
	c1.setProjection(setProjectionParams{
		Server:      "svc",
		Tool:        "get_item",
		Projection:  map[string]any{"exclude": []string{"secret"}},
		SessionOnly: false,
	})
	assertSessionIsolation(t, cfg, c2)
}
