package server

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/getfusi/mini/internal/config"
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

func (s *Server) reloadServerFiles() (any, error) {
	servers, err := config.LoadServers(s.configDir)
	if err != nil {
		return nil, err
	}
	names, err := s.namesToApply()
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		unlock := s.serverLocks.lock(name)
		s.reconcileLocked(name)
		unlock()
	}
	return buildReloadResult(servers, projectionCounts(loadedProjections(servers.Loaded))), nil
}

func buildReloadResult(servers config.Servers, fresh map[string]int) map[string]any {
	result := map[string]any{
		"ok":     !servers.HasProblems(),
		"loaded": fresh,
	}
	if servers.HasProblems() {
		result["source_errors"] = sourceErrorPaths(servers.Problems())
	}
	return result
}

func sourceErrorPaths(errors []config.SourceError) []string {
	paths := make([]string, len(errors))
	for i, se := range errors {
		paths[i] = se.Path
	}
	slices.Sort(paths)
	return paths
}

// The poll reads every file on every tick, so a file left broken would otherwise warn every few seconds.
type loggedProblems struct {
	mu       sync.Mutex
	byServer map[string]string
}

func (l *loggedProblems) isNew(name, problem string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.byServer[name] == problem {
		return false
	}
	if l.byServer == nil {
		l.byServer = make(map[string]string)
	}
	l.byServer[name] = problem
	return true
}

func (l *loggedProblems) forget(name string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.byServer, name)
}

func (s *Server) logFileProblem(name, message string, err error) {
	if !s.loggedProblems.isNew(name, err.Error()) {
		return
	}
	s.logger.Warn(message, "server", name, "path", config.ServerPath(s.configDir, name), "err", err)
}

func (s *Server) brokenServerOutcome(name string) string {
	if s.isKnownServer(name) {
		return "keeping the config it last loaded"
	}
	return "skipping the server"
}

func (s *Server) brokenProjectionsOutcome(name string) string {
	if s.projections.has(name) {
		return "keeping the server's previous projections"
	}
	return "the server has no projections until the file loads"
}

func loadedProjections(servers []config.ServerConfig) map[string]map[string]*config.ProjectionConfig {
	projections := make(map[string]map[string]*config.ProjectionConfig, len(servers))
	for _, sc := range servers {
		if sc.Projections != nil {
			projections[sc.Name] = sc.Projections
		}
	}
	return projections
}

func projectionCounts(projections map[string]map[string]*config.ProjectionConfig) map[string]int {
	counts := make(map[string]int, len(projections))
	for serverName, tools := range projections {
		counts[serverName] = len(tools)
	}
	return counts
}
