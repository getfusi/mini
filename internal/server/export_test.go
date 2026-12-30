//go:build test

package server

import (
	"context"
	"fmt"
	"sync/atomic"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/transport"
)

// IsOpening reports whether the named server's open loop is running, on a first connect or a reconnect.
func (s *Server) IsOpening(serverName string) bool {
	u := s.upstreams.get(serverName)
	return u != nil && u.isOpenLoopRunning()
}

// AddUpstream replaces whatever runs under sc's name; a failed open leaves the name with no server.
func (s *Server) AddUpstream(ctx context.Context, sc config.ServerConfig) error {
	err := s.removeThenOpen(ctx, s.newUpstreamServer(sc))
	s.notifyIfToolsChanged()
	return err
}

func (s *Server) AddConnection(ctx context.Context, sc config.ServerConfig, conn transport.Connection) error {
	u := s.newUpstreamServer(sc)
	openFirstWith(u, conn)
	err := s.removeThenOpen(ctx, u)
	s.notifyIfToolsChanged()
	return err
}

func (s *Server) removeThenOpen(ctx context.Context, u *upstreamServer) error {
	unlock := s.serverLocks.lock(u.cfg.Name)
	defer unlock()
	s.remove(u.cfg.Name, retireReplaced)
	return s.openAndReplace(ctx, u)
}

// Later opens, such as a reconnect's, open as usual.
func openFirstWith(u *upstreamServer, conn transport.Connection) {
	realOpen := u.open
	var opened atomic.Bool
	u.open = func(ctx context.Context, sc config.ServerConfig, dir string) (transport.Connection, transport.ToolList, error) {
		if opened.Swap(true) {
			return realOpen(ctx, sc, dir)
		}
		tools, err := conn.ListTools(ctx)
		if err != nil {
			conn.Close() //nolint:errcheck // ListTools failure is returned; Close only releases the unregistered connection.
			return nil, transport.ToolList{}, fmt.Errorf("list tools from %s: %w", u.cfg.Name, err)
		}
		return conn, tools, nil
	}
}

func (s *Server) start(sc config.ServerConfig) *upstreamServer {
	return s.startWith(sc, nil)
}

func (s *Server) startWith(sc config.ServerConfig, open openFunc) *upstreamServer {
	u := s.newUpstreamServer(sc)
	if open != nil {
		u.open = open
	}
	unlock := s.serverLocks.lock(sc.Name)
	s.replace(sc.Name, u)
	unlock()
	return u
}

// The server stays connecting, its open loop held, until it is removed.
func (s *Server) startNeverConnecting(sc config.ServerConfig) *upstreamServer {
	return s.startWith(
		sc,
		func(ctx context.Context, _ config.ServerConfig, _ string) (transport.Connection, transport.ToolList, error) {
			<-ctx.Done()
			return nil, transport.ToolList{}, ctx.Err()
		},
	)
}

func (s *Server) startFailing(sc config.ServerConfig, terminalErr error) *upstreamServer {
	u := s.startWith(
		sc,
		func(context.Context, config.ServerConfig, string) (transport.Connection, transport.ToolList, error) {
			return nil, transport.ToolList{}, terminalErr
		},
	)
	u.group.Wait()
	return u
}

func (s *Server) RunConfigReload(ctx context.Context, afterCheck func()) {
	s.runConfigReload(ctx, afterCheck)
}

func (s *Server) SetLiveProjections(server string, rules map[string]*config.ProjectionConfig) {
	s.projections.setServer(server, rules)
}

// WaitForOpenLoops waits until no server's open loop is running: a first connect or reconnect has
// finished, and a reconnect started after it returns isn't dropped as one already under way.
func (s *Server) WaitForOpenLoops() {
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

func (s *Server) isUpstreamConnected(name string) bool {
	u := s.upstreams.get(name)
	return u != nil && u.currentConn() != nil
}

// ListInCatalog makes added match a catalog server at listed that uses a browser login; the real ones aren't local.
func (s *Server) ListInCatalog(added, listed string) {
	others := s.catalogLogin
	s.catalogLogin = func(url string) (string, bool) {
		if url == added {
			return listed, true
		}
		return others(url)
	}
}

func (s *Server) ConfigDir() string { return s.configDir }

func (s *Server) LiveProjection(server, tool string) *config.ProjectionConfig {
	return s.projections.snapshot(server)[tool]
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
