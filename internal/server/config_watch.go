package server

import (
	"context"
	"sync"
	"time"
)

const configPollInterval = 5 * time.Second

// StartConfigReload applies server and projection edits on disk to a live
// server without restart. Stops when ctx is canceled or the server closes.
func (s *Server) StartConfigReload(ctx context.Context) {
	s.reloadLoop.start(ctx, func(ctx context.Context) { s.runConfigReload(ctx, nil) })
}

type backgroundLoop struct {
	mu      sync.Mutex
	stopped bool
	cancel  context.CancelFunc
	wg      sync.WaitGroup
}

func (l *backgroundLoop) start(ctx context.Context, run func(context.Context)) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.stopped || l.cancel != nil {
		return
	}
	ctx, l.cancel = context.WithCancel(ctx)
	l.wg.Add(1)
	go func() {
		defer l.wg.Done()
		run(ctx)
	}()
}

func (l *backgroundLoop) stop() {
	l.mu.Lock()
	l.stopped = true
	cancel := l.cancel
	l.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	l.wg.Wait()
}

func (s *Server) runConfigReload(ctx context.Context, afterCheck func()) {
	if afterCheck == nil {
		afterCheck = func() {}
	}
	// An edit made between startup's read and this poller is only caught by applying the config once now.
	s.applyServerFiles()
	s.notifyIfToolsChanged()
	ticker := s.clock.NewTicker(configPollInterval)
	defer ticker.Stop()
	afterCheck()
	for {
		select {
		case <-ticker.Chan():
			s.applyServerFiles()
			s.notifyIfToolsChanged()
			afterCheck()
		case <-ctx.Done():
			return
		}
	}
}
