package server

import "sync"

type goroutineGroup struct {
	mu      sync.Mutex
	stopped bool
	wg      sync.WaitGroup
}

func (g *goroutineGroup) Go(f func()) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.stopped {
		return false
	}
	// under the lock markStopped takes, so no Add can race the Wait that follows a stop
	g.wg.Go(f)
	return true
}

func (g *goroutineGroup) Stopped() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stopped
}

func (g *goroutineGroup) markStopped() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.stopped = true
}

func (g *goroutineGroup) Wait() { g.wg.Wait() }
