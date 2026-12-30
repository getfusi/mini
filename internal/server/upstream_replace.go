package server

import (
	"context"
	"errors"
	"fmt"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/transport"
)

type retireReason int

const (
	retireRemoved retireReason = iota
	retireReplaced
)

func (r retireReason) loginCancelReason() error {
	if r == retireRemoved {
		return errLoginServerGone
	}
	return errLoginSettingsEdit
}

// replace, replaceConnected, replaceNeedingLogin, replaceReportingFirstAttempt and remove are the only ways running
// incarnations change before Close; each runs under the name's lock and stops the previous incarnation before starting the next.
func (s *Server) replace(name string, next *upstreamServer) {
	if s.swapIn(name, next, retireReplaced) {
		s.startOpenLoop(next, openLoopParams{immediate: true})
	}
}

func (s *Server) replaceConnected(u *upstreamServer, c connected) error {
	if !s.swapIn(u.cfg.Name, u, retireReplaced) {
		c.conn.Close() //nolint:errcheck // The install is refused; Close only releases the unused connection.
		return fmt.Errorf("server %q: %w", u.cfg.Name, errClosed)
	}
	s.adoptConn(u, c.conn, c.tools)
	return nil
}

// replaceNeedingLogin takes a server whose connect was just refused for want of a login, so it isn't tried again.
func (s *Server) replaceNeedingLogin(u *upstreamServer) error {
	if !s.swapIn(u.cfg.Name, u, retireReplaced) {
		return fmt.Errorf("server %q: %w", u.cfg.Name, errClosed)
	}
	s.recordFailure(u, needsLoginStatus{})
	return nil
}

func (s *Server) openAndReplace(ctx context.Context, u *upstreamServer) error {
	conn, tools, err := u.openMainProcess(ctx, u.cfg)
	if err != nil {
		u.cancel()
		return err
	}
	return s.replaceConnected(u, connected{conn: conn, tools: tools})
}

// firstAttempt is a new incarnation's first connect; after a failure a retry can fix, the open loop goes on retrying.
type firstAttempt struct {
	u      *upstreamServer
	result chan error
}

// wait reports no failure for an incarnation retired meanwhile: what retired it handles the server.
func (a *firstAttempt) wait() error {
	err := <-a.result
	if a.u.group.Stopped() {
		return nil
	}
	return err
}

func (s *Server) replaceReportingFirstAttempt(name string, next *upstreamServer) *firstAttempt {
	attempt := &firstAttempt{u: next, result: make(chan error, 1)}
	started := s.swapIn(name, next, retireReplaced) &&
		s.startOpenLoop(next, openLoopParams{immediate: true, firstAttempt: attempt.result})
	if !started {
		attempt.result <- fmt.Errorf("server %q: %w", name, errClosed)
	}
	return attempt
}

func (s *Server) remove(name string, reason retireReason) {
	s.swapIn(name, nil, reason)
}

func (s *Server) swapIn(name string, next *upstreamServer, reason retireReason) bool {
	prev, ok := s.upstreams.swap(name, next)
	if !ok {
		return false
	}
	// Retiring with nothing to replace would forget the provider a synchronous Open just attached to
	// next's connection, which then refuses to authorize.
	if prev != nil {
		s.retire(prev.cfg.Name, prev, reason)
		if prev.cfg.Name != name {
			s.projections.forget(prev.cfg.Name)
		}
	} else if next == nil {
		s.retire(name, nil, reason)
	}
	s.startupChanged.signal()
	if next != nil {
		s.projections.seedIfAbsent(next.cfg.Name, next.cfg.Projections)
	}
	return true
}

// retire takes a nil u when nothing runs, since a pending login, a provider or projections may still be left.
func (s *Server) retire(name string, u *upstreamServer, reason retireReason) {
	s.logins.cancel(name, reason.loginCancelReason())
	if u != nil {
		u.beginStop()
	}
	// A token refresh runs under the provider's lifetime, not the incarnation's, so only Forget
	// ends one; the second Forget drops a provider a dying attempt re-created meanwhile.
	s.providerRegistry.Forget(name)
	if u != nil {
		u.closeConn()
		u.awaitStopped()
	}
	s.providerRegistry.Forget(name)
	s.reg.RemoveServer(name)
	if u != nil {
		s.sessions.closeServerConnections(u)
		s.sessionsByFolder.closeServerConnections(u)
	}
	if reason == retireRemoved {
		s.projections.forget(name)
	}
}

// beginStop leaves the connection open for closeConn: HTTP Close waits for the notification listener, which may be in
// a token refresh that only ending the provider stops.
func (u *upstreamServer) beginStop() {
	u.mu.Lock()
	u.group.markStopped()
	u.mu.Unlock()
	u.refresher.stop()
	u.cancel()
}

func (u *upstreamServer) closeConn() {
	u.mu.RLock()
	conn := u.conn
	u.mu.RUnlock()
	// Outside u.mu: HTTP Close waits for notification callbacks that take u.mu.
	if conn != nil {
		conn.Close() //nolint:errcheck // Stopping has no caller to receive connection cleanup errors.
	}
}

func (u *upstreamServer) awaitStopped() { u.group.Wait() }

func (s *Server) ConnectUpstreams(servers []config.ServerConfig) {
	for _, sc := range servers {
		if sc.IsEnabled() {
			s.startUnlessRunning(sc)
		}
	}
}

func (s *Server) startUnlessRunning(sc config.ServerConfig) {
	unlock := s.serverLocks.lock(sc.Name)
	defer unlock()
	if s.upstreams.get(sc.Name) != nil {
		s.logger.Info("startup connect skipped, the server is already running", "server", sc.Name)
		return
	}
	s.replace(sc.Name, s.newUpstreamServer(sc))
}

var errClosed = errors.New("mini is shutting down")

type connected struct {
	conn  transport.Connection
	tools transport.ToolList
}
