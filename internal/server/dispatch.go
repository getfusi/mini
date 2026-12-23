package server

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/getfusi/mini/internal/invoke"
	"github.com/getfusi/mini/internal/transport"
)

type dispatchParams struct {
	Upstream  *upstreamServer
	Tool      string
	Args      map[string]any
	Session   *Session
	MRTR      *transport.ToolCallMRTR
	connOwner *Session // nil means the server's main connection
}

func (p dispatchParams) toolCall() transport.ToolCallParams {
	return transport.NewToolCallParams(p.Tool, p.Args, p.MRTR)
}

func (s *Server) dispatchRaw(ctx context.Context, p dispatchParams) (json.RawMessage, int64, error) {
	start := s.clock.Now()
	call := invoke.ToolCall{Server: p.Upstream.cfg, ConfigDir: s.configDir, Tool: p.Tool}
	raw, err := s.callWithinTimeouts(ctx, call, p)
	return raw, s.clock.Since(start).Milliseconds(), invoke.ExplainInputRequired(p.Upstream.cfg.Name, err)
}

func (s *Server) callWithinTimeouts(
	ctx context.Context,
	call invoke.ToolCall,
	p dispatchParams,
) (json.RawMessage, error) {
	owner, release := s.separateConnOwner(p.Upstream, p.Session)
	defer release()
	p.connOwner = owner
	if p.startsCommand() {
		// Not on tool_timeout, or a tool with a limit shorter than its server's start could never run.
		err := invoke.WithinStartTimeout(ctx, call, func(ctx context.Context) error {
			_, err := s.getOrDialSessionConn(ctx, p.Upstream, p.connOwner)
			return err
		})
		if err != nil {
			return nil, err
		}
	}
	return invoke.WithinToolTimeout(ctx, call, func(ctx context.Context) (json.RawMessage, error) {
		return s.callBySessionMode(ctx, p)
	})
}

func (p dispatchParams) startsCommand() bool {
	return p.connOwner != nil && !p.Upstream.cfg.IsHTTPTransport() && !p.Upstream.group.Stopped()
}

func (s *Server) callBySessionMode(ctx context.Context, p dispatchParams) (json.RawMessage, error) {
	if p.Upstream.group.Stopped() {
		return nil, fmt.Errorf("server %q was reconfigured or removed; try again", p.Upstream.cfg.Name)
	}
	if p.connOwner != nil {
		return s.callOwned(ctx, p)
	}
	return s.callShared(ctx, p)
}

func (s *Server) callShared(ctx context.Context, p dispatchParams) (json.RawMessage, error) {
	// The call runs outside u.mu, so a reconnect needn't wait for in-flight calls. Closing mid-call is safe: HTTP
	// Close stops only the notification listener, and stdio Close fails the call before it ends the subprocess.
	conn := p.Upstream.currentConn()
	if conn == nil {
		return nil, fmt.Errorf("server %q is still connecting; try again in a few seconds", p.Upstream.cfg.Name)
	}
	raw, err := p.Upstream.callTool(ctx, conn, p.toolCall())
	if needsReconnect(err) {
		s.reconnect(p.Upstream)
	}
	return raw, err
}

func (s *Server) callOwned(ctx context.Context, p dispatchParams) (json.RawMessage, error) {
	conn, err := s.getOrDialSessionConn(ctx, p.Upstream, p.connOwner)
	if err != nil {
		return nil, fmt.Errorf("connect: %w", err)
	}
	raw, err := p.Upstream.callTool(ctx, conn, p.toolCall())
	if needsReconnect(err) {
		s.evictAndCloseOwnedConn(p, conn, err)
	}
	return raw, err
}

func (s *Server) evictAndCloseOwnedConn(p dispatchParams, conn transport.Connection, err error) {
	s.logger.Warn("closing a failed connection", "server", p.Upstream.cfg.Name, "err", err)
	p.connOwner.ForgetAndCloseConn(p.Upstream, conn)
}

func (s *Server) getOrDialSessionConn(
	ctx context.Context,
	upstream *upstreamServer,
	session *Session,
) (transport.Connection, error) {
	unlock, err := session.lockDial(ctx, upstream)
	if err != nil {
		return nil, err
	}
	defer unlock()
	if conn := reusableSessionConn(upstream, session); conn != nil {
		return conn, nil
	}
	conn, err := s.openSessionConn(ctx, upstream, session)
	if err != nil {
		return nil, err
	}
	// Store before the Stopped check: retire stops the server before closing session connections, so one side
	// always catches this one.
	session.SetConn(upstream, conn)
	return refuseIfRetiredWhileDialing(upstream, conn, session)
}

func (s *Server) openSessionConn(
	ctx context.Context,
	upstream *upstreamServer,
	session *Session,
) (transport.Connection, error) {
	if upstream.cfg.IsHTTPTransport() {
		conn, _, err := upstream.open(ctx, upstream.cfg, "")
		return conn, err
	}
	conn, _, err := upstream.open(ctx, upstream.cfg, session.allowedServerFolder().path)
	if err != nil {
		return nil, s.suggestSharedMode(upstream, err)
	}
	s.logAddedTools(upstream.cfg.Name, conn)
	return conn, nil
}

func (s *Server) suggestSharedMode(upstream *upstreamServer, err error) error {
	exited := transport.IsConnectionError(err)
	if !exited || !runsPerFolder(upstream.cfg) || !upstream.isMainProcessConnected() {
		return err
	}
	name := upstream.cfg.Name
	return fmt.Errorf("%w; if %s can only run one copy at a time, set session_mode: shared in %s",
		err, name, s.serverFilePath(name))
}

func refuseIfRetiredWhileDialing(
	upstream *upstreamServer,
	conn transport.Connection,
	session *Session,
) (transport.Connection, error) {
	if !upstream.group.Stopped() {
		return conn, nil
	}
	session.ForgetAndCloseConn(upstream, conn)
	session.deleteDialLock(upstream)
	return nil, fmt.Errorf("server %q was reconfigured or removed while connecting; try again", upstream.cfg.Name)
}

func closedConnection(conn transport.Connection) bool {
	c, ok := conn.(interface{ IsClosed() bool })
	return ok && c.IsClosed()
}

func reusableSessionConn(upstream *upstreamServer, session *Session) transport.Connection {
	conn := session.Conn(upstream)
	if conn != nil && closedConnection(conn) {
		session.ForgetAndCloseConn(upstream, conn)
		return nil
	}
	return conn
}
