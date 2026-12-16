//go:build integration

package integration_test

import (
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
