//go:build test

package server

import (
	"context"
	"fmt"
	"sync/atomic"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/transport"
)

// IsReconnecting reports whether the named server's open loop is running.
func (s *Server) IsReconnecting(serverName string) bool {
	u := s.upstreams.get(serverName)
	return u != nil && u.isOpenLoopRunning()
}

func (s *Server) AddUpstream(ctx context.Context, sc config.ServerConfig) error {
	return s.addUpstream(ctx, s.newUpstreamServer(sc))
}

func (s *Server) AddConnection(ctx context.Context, sc config.ServerConfig, conn transport.Connection) error {
	u := s.newUpstreamServer(sc)
	handOver(u, conn)
	return s.addUpstream(ctx, u)
}

func (s *Server) addUpstream(ctx context.Context, u *upstreamServer) error {
	unlock := s.serverLocks.lock(u.cfg.Name)
	defer unlock()
	s.remove(u.cfg.Name, retireReplaced)
	return s.openAndReplace(ctx, u)
}

// handOver makes u's first open return conn; later opens, such as a reconnect's, dial as usual.
func handOver(u *upstreamServer, conn transport.Connection) {
	dial := u.open
	var handedOver atomic.Bool
	u.open = func(ctx context.Context, sc config.ServerConfig) (transport.Connection, transport.ToolList, error) {
		if handedOver.Swap(true) {
			return dial(ctx, sc)
		}
		tools, err := conn.ListTools(ctx)
		if err != nil {
			conn.Close() //nolint:errcheck // ListTools failure is returned; Close only releases the unregistered connection.
			return nil, transport.ToolList{}, fmt.Errorf("list tools from %s: %w", sc.Name, err)
		}
		return conn, tools, nil
	}
}

func (s *Server) RunConfigReload(ctx context.Context, afterCheck func()) {
	s.runConfigReload(ctx, afterCheck)
}

func (s *Server) ReplaceProjections(p map[string]map[string]*config.ProjectionConfig) {
	s.replaceProjections(p, config.Servers{})
}

// WaitForStartupConnects waits until no server's open loop is running, so a reconnect started
// after it returns isn't dropped as one already under way.
func (s *Server) WaitForStartupConnects() {
	for {
		changed := s.startupChanged.wait()
		if !s.anyOpening() {
			return
		}
		<-changed
	}
}

func (s *Server) anyOpening() bool {
	for _, u := range s.upstreams.snapshot() {
		if u.isOpenLoopRunning() {
			return true
		}
	}
	return false
}

func (s *Server) WaitForLogins() { s.logins.wait() }

func (s *Server) ConfigDir() string { return s.configDir }

func (s *Server) LiveProjection(server, tool string) *config.ProjectionConfig {
	s.stateMu.RLock()
	defer s.stateMu.RUnlock()
	return s.projections[server][tool]
}

const ConfigPollInterval = configPollInterval

// NameLockCallers counts the calls holding or waiting on name's lock.
func (s *Server) NameLockCallers(name string) int {
	s.serverLocks.mu.Lock()
	defer s.serverLocks.mu.Unlock()
	if nl := s.serverLocks.locks[name]; nl != nil {
		return nl.refs
	}
	return 0
}

func (s *Server) NameLockHeld(name string) bool {
	s.serverLocks.mu.Lock()
	defer s.serverLocks.mu.Unlock()
	nl := s.serverLocks.locks[name]
	if nl == nil || nl.TryLock() {
		if nl != nil {
			nl.Unlock()
		}
		return false
	}
	return true
}
