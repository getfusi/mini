package server

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/getfusi/mini/internal/clock"
)

var errStoppedWaiting = errors.New("mini is shutting down")

// Codex keeps the first tools/list it gets for the whole session, so a list built before the servers
// connect would hide their tools for good; waitForStartup holds it until no server is still connecting.
func (s *Server) waitForStartup(ctx context.Context) error {
	if _, _, connecting := s.startupWaitTarget(); !connecting {
		return nil
	}
	// Each config edit opens a new window, so repeated edits must not extend one listing past the
	// client's request timeout.
	hold, endHold := clock.WithTimeout(ctx, s.clock, startupHold)
	defer endHold()
	for {
		changed, until, connecting := s.startupWaitTarget()
		if !connecting {
			return nil
		}
		timer := s.clock.NewTimer(s.clock.Until(until))
		err := s.awaitStartupChange(hold, changed, timer.Chan())
		timer.Stop()
		if errors.Is(err, errStoppedWaiting) {
			return err
		}
		if err != nil {
			return ctx.Err() // nil when only the hold ran out
		}
	}
}

func (s *Server) awaitStartupChange(ctx context.Context, changed <-chan struct{}, windowEnd <-chan time.Time) error {
	// Closing stdin doesn't end the wait: like any in-flight request, a piped tools/list still gets
	// its answer, and an MCP client shutting down follows up with SIGTERM.
	select {
	case <-changed:
		return nil
	case <-windowEnd:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-s.stopWaiting:
		return errStoppedWaiting
	}
}

func (s *Server) startupWaitTarget() (changed <-chan struct{}, until time.Time, connecting bool) {
	changed = s.startupChanged.wait()
	now := s.clock.Now()
	for _, u := range s.upstreams.snapshot() {
		if u.startupState(now).phase() == phaseConnecting {
			return changed, u.windowEnd(), true
		}
	}
	return nil, time.Time{}, false
}

func (s *Server) waitForFirstConnect(ctx context.Context, u *upstreamServer) {
	for waited := false; ; waited = true {
		// Two connects at once would both renew a login that is due.
		changed, now := s.startupChanged.wait(), s.clock.Now()
		connecting := u.isFirstConnecting(now) || waited && u.isFinishingConnect(now)
		if !connecting {
			return
		}
		windowEnd := s.clock.NewTimer(u.windowEnd().Sub(now))
		err := s.awaitStartupChange(ctx, changed, windowEnd.Chan())
		windowEnd.Stop()
		if err != nil {
			return
		}
	}
}

func (u *upstreamServer) isFirstConnecting(now time.Time) bool {
	u.mu.RLock()
	defer u.mu.RUnlock()
	return !u.group.Stopped() && u.lastConnectErr == nil && u.startupStateLocked(now).phase() == phaseConnecting
}

func (u *upstreamServer) isFinishingConnect(now time.Time) bool {
	u.mu.RLock()
	defer u.mu.RUnlock()
	return !u.group.Stopped() && u.ready && u.openLoopRunning && now.Before(u.windowEnd())
}

// ReleaseShutdownHolds ends startup waits and notification streams, which would otherwise hold an HTTP
// shutdown's drain open until its deadline; in-flight tool calls still drain.
func (s *Server) ReleaseShutdownHolds() {
	s.stopWaitingOnce.Do(func() { close(s.stopWaiting) })
}

// A broadcast waiter takes the channel before reading the state it guards, so it never misses a change after its read.
type broadcast struct {
	mu sync.Mutex
	ch chan struct{}
}

func newBroadcast() *broadcast {
	return &broadcast{ch: make(chan struct{})}
}

func (b *broadcast) wait() <-chan struct{} {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.ch
}

func (b *broadcast) signal() {
	b.mu.Lock()
	defer b.mu.Unlock()
	close(b.ch)
	b.ch = make(chan struct{})
}
