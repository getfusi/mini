package server

import "fmt"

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

// replace, replaceConnected, replaceReportingFirstAttempt and remove are the only ways running incarnations change
// before Close; each runs under the name's lock and stops the previous incarnation before starting the next.
func (s *Server) replace(name string, next *upstreamServer) {
	if s.swapIn(name, next, retireReplaced) {
		s.start(next)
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
	if prev != nil || next == nil {
		s.retire(name, prev, reason)
	}
	s.startupChanged.signal()
	if next != nil {
		s.seedProjectionsIfNone(next.cfg)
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
	s.sessions.closeServerConnections(name)
	if reason == retireRemoved {
		s.stateMu.Lock()
		delete(s.projections, name)
		s.stateMu.Unlock()
	}
}
