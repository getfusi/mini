package server

import (
	"context"
	"errors"
	"time"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/invoke"
	"github.com/getfusi/mini/internal/transport"
)

func (s *Server) start(u *upstreamServer) {
	s.startOpenLoop(u, openLoopParams{immediate: true})
}

func (s *Server) maybeReconnect(u *upstreamServer, err error) {
	if err == nil || !isConnError(err) || errors.Is(err, transport.ErrReauthRequired) {
		return
	}
	s.startOpenLoop(u, openLoopParams{})
}

type openLoopParams struct {
	immediate    bool
	firstAttempt chan error // buffered; gets the first attempt's result, even when the loop stops first
}

func (p *openLoopParams) reportFirstAttempt(err error) {
	if p.firstAttempt != nil {
		p.firstAttempt <- err
		p.firstAttempt = nil
	}
}

func (s *Server) startOpenLoop(u *upstreamServer, p openLoopParams) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	// A failure a retry can't fix ends the loop for good: only a replace, once its remedy is
	// applied, opens the server again.
	if u.openLoopRunning || u.failure != nil {
		return false
	}
	u.openLoopRunning = u.group.Go(func() { s.runOpenLoop(u, p) })
	return u.openLoopRunning
}

func (s *Server) runOpenLoop(u *upstreamServer, p openLoopParams) {
	defer s.endOpening(u)
	defer p.reportFirstAttempt(context.Canceled)
	backoff := time.Second
	if !p.immediate {
		if !s.sleepBackoff(u.ctx, backoff) {
			return
		}
		backoff = nextBackoff(backoff)
	}
	for {
		conn, tools, err := s.openUpstream(u.ctx, u.cfg)
		if err == nil {
			s.adoptConn(u, conn, tools)
			p.reportFirstAttempt(nil)
			return
		}
		p.reportFirstAttempt(err)
		if !s.retryOpenAfter(u, err, backoff) || !s.sleepBackoff(u.ctx, backoff) {
			return
		}
		backoff = nextBackoff(backoff)
	}
}

func (s *Server) endOpening(u *upstreamServer) {
	u.mu.Lock()
	u.openLoopRunning = false
	u.mu.Unlock()
	s.startupChanged.signal()
}

func (u *upstreamServer) isOpenLoopRunning() bool {
	u.mu.RLock()
	defer u.mu.RUnlock()
	return u.openLoopRunning
}

func (s *Server) retryOpenAfter(u *upstreamServer, err error, backoff time.Duration) bool {
	name := u.cfg.Name
	if u.ctx.Err() != nil {
		return false
	}
	if failure, terminal := terminalStartupFailure(err); terminal {
		s.logger.Warn(failure.logMessage(), "server", name, "err", transport.RedactedError(err))
		s.recordFailure(u, failure)
		return false
	}
	u.mu.Lock()
	u.lastConnectErr = err
	u.mu.Unlock()
	s.startupChanged.signal()
	if u.currentConn() == nil {
		s.logger.Warn(
			"upstream unavailable at startup, retrying",
			"server",
			name,
			"err",
			transport.RedactedError(err),
			"backoff",
			backoff,
		)
	} else {
		s.logger.Warn("reconnect failed", "server", name, "err", transport.RedactedError(err), "backoff", backoff)
	}
	return true
}

func (s *Server) sleepBackoff(ctx context.Context, d time.Duration) bool {
	t := s.clock.NewTimer(d)
	select {
	case <-ctx.Done():
		t.Stop()
		return false
	case <-t.Chan():
		return true
	}
}

func nextBackoff(d time.Duration) time.Duration {
	if d < 64*time.Second {
		return d * 2
	}
	return d
}

func (s *Server) adoptConn(u *upstreamServer, conn transport.Connection, toolList transport.ToolList) {
	u.mu.Lock()
	if u.group.Stopped() {
		u.mu.Unlock()
		conn.Close() //nolint:errcheck // The incarnation was stopped; Close only releases the unused connection.
		return
	}
	old, hook := u.conn, u.onReconnect
	u.conn = conn
	u.adoptToolList(toolList)
	s.publishTools(u, toolList.Tools)
	u.ready, u.lastConnectErr = true, nil
	u.mu.Unlock()
	s.startupChanged.signal()
	// Outside u.mu: HTTP Close waits for notification callbacks that take u.mu.
	if old != nil {
		old.Close() //nolint:errcheck // The replacement is installed; Close only releases the stale connection.
	}
	s.attachNotificationHandler(u, conn)
	s.notifyAllSessions()
	s.logger.Info("upstream connected", "server", u.cfg.Name, "tools", len(toolList.Tools))
	if old != nil && hook != nil {
		hook()
	}
}

// recordFailure keeps the tools published, so calls get the failure's remedy until the watcher replaces the server.
func (s *Server) recordFailure(u *upstreamServer, failure startupFailure) {
	// now, not before connecting, so a token mini refreshed during that attempt doesn't count as a new login
	loginSavedAt := s.loginSavedAt(u.cfg.Name)
	detected := u.cfg
	config.MergeDetectedOAuth(s.configDir, &detected)
	u.mu.Lock()
	defer s.startupChanged.signal()
	defer u.mu.Unlock()
	if u.group.Stopped() {
		return
	}
	u.ready = false
	u.failure = failure
	u.loginSavedAt = loginSavedAt
	u.detectedAuth = detected.Auth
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

func (s *Server) newConfigServer(sc config.ServerConfig) *upstreamServer {
	return s.newUpstreamServer(sc, upstreamOrigin{fromConfig: true})
}

func (s *Server) openUpstream(
	ctx context.Context,
	sc config.ServerConfig,
) (transport.Connection, transport.ToolList, error) {
	return invoke.Open(ctx, invoke.OpenParams{DialParams: invoke.DialParams{
		Logger: s.logger, Config: s.cfg, Server: sc, Clock: s.clock,
		ConfigDir: s.configDir, ProviderRegistry: s.providerRegistry,
	}})
}

// SetReconnectHook sets a callback that fires after the named server reconnects on its own, so tests needn't poll.
func (s *Server) SetReconnectHook(serverName string, fn func()) {
	u := s.upstreams.get(serverName)
	if u == nil {
		return
	}
	u.mu.Lock()
	u.onReconnect = fn
	u.mu.Unlock()
}

// IsReconnecting reports whether the named server's open loop is running.
func (s *Server) IsReconnecting(serverName string) bool {
	u := s.upstreams.get(serverName)
	return u != nil && u.isOpenLoopRunning()
}

type upstreamOrigin struct {
	fromConfig bool
}

func (s *Server) newUpstreamServer(sc config.ServerConfig, origin upstreamOrigin) *upstreamServer {
	ctx, cancel := context.WithCancel(context.Background())
	perm := sc.Permissions
	sc.Permissions = nil // appliedPermissions is the only copy, since an edit changes it in place
	u := &upstreamServer{
		cfg: sc, fromConfig: origin.fromConfig, saved: withOwnAuth(sc), appliedPermissions: perm,
		holdStartedAt: s.clock.Now(), ctx: ctx, cancel: cancel, clock: s.clock,
	}
	u.refresher.startWorker = func() bool { return u.group.Go(func() { s.runToolRefreshes(u.ctx, u) }) }
	if sc.MaxPendingRequests > 0 {
		u.sem = make(chan struct{}, sc.MaxPendingRequests)
	}
	return u
}

// The record outlives its config, whose Auth goes on to connect and log in; a write through it would look like an edit.
func withOwnAuth(sc config.ServerConfig) config.ServerConfig {
	sc.Auth = sc.Auth.Clone()
	return sc
}
