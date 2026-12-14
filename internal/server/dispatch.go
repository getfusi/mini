package server

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/invoke"
	"github.com/getfusi/mini/internal/transport"
)

type dispatchParams struct {
	Upstream *upstreamServer
	Tool     string
	Args     map[string]any
	Session  *Session
	MRTR     *transport.ToolCallMRTR
}

func (p dispatchParams) toolCall() transport.ToolCallParams {
	return transport.NewToolCallParams(p.Tool, p.Args, p.MRTR)
}

func (s *Server) dispatchRaw(ctx context.Context, p dispatchParams) (json.RawMessage, int64, error) {
	ctx, cancel := applyToolTimeout(ctx, p.Upstream.cfg.ToolTimeout)
	defer cancel()
	start := s.clock.Now()
	raw, err := s.callBySessionMode(ctx, p)
	return raw, s.clock.Since(start).Milliseconds(), invoke.ExplainInputRequired(p.Upstream.cfg.Name, err)
}

func (s *Server) callBySessionMode(ctx context.Context, p dispatchParams) (json.RawMessage, error) {
	if p.Upstream.cfg.SessionMode == config.SessionModePerSession {
		return s.callPerSession(ctx, p)
	}
	return s.callShared(ctx, p)
}

func (s *Server) callShared(ctx context.Context, p dispatchParams) (json.RawMessage, error) {
	// The call runs outside u.mu, so a reconnect needn't wait for in-flight calls. Closing mid-call is safe: HTTP
	// Close stops only the notification listener, and stdio Close kills the subprocess, which fails the call.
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

func (s *Server) callPerSession(ctx context.Context, p dispatchParams) (json.RawMessage, error) {
	conn, err := s.getOrDialSessionConn(ctx, p.Upstream, p.Session)
	if err != nil {
		return nil, fmt.Errorf("per_session dial: %w", err)
	}
	raw, err := p.Upstream.callTool(ctx, conn, p.toolCall())
	if needsReconnect(err) {
		s.evictAndCloseSessionConn(p, conn, err)
	}
	return raw, err
}

func (s *Server) evictAndCloseSessionConn(p dispatchParams, conn transport.Connection, err error) {
	s.logger.Warn("evicting per-session connection", "server", p.Upstream.cfg.Name, "err", err)
	p.Session.EvictConn(p.Upstream.cfg.Name, conn)
	conn.Close() //nolint:errcheck // The call error is returned; Close only releases the evicted connection.
}

func (s *Server) getOrDialSessionConn(
	ctx context.Context,
	upstream *upstreamServer,
	session *Session,
) (transport.Connection, error) {
	if conn := session.Conn(upstream.cfg.Name); conn != nil {
		return conn, nil
	}
	conn, err := session.dialOnceFor(upstream.cfg.Name, func() (transport.Connection, error) {
		return s.dialPerSessionConn(ctx, upstream, session)
	})
	if err != nil {
		return nil, err
	}
	return s.checkDialedConn(upstream.cfg.Name, conn, session)
}

func (s *Server) checkDialedConn(
	name string,
	conn transport.Connection,
	session *Session,
) (transport.Connection, error) {
	if s.isUpstreamConnected(name) {
		return conn, nil
	}
	session.RemoveConn(name)
	conn.Close() //nolint:errcheck // The removal error is returned; Close only releases the stale connection.
	return nil, fmt.Errorf("server %q removed during dial", name)
}

func (s *Server) dialPerSessionConn(
	ctx context.Context,
	upstream *upstreamServer,
	session *Session,
) (transport.Connection, error) {
	if conn := session.Conn(upstream.cfg.Name); conn != nil {
		return conn, nil
	}
	conn, _, err := upstream.open(ctx)
	if err != nil {
		return nil, err
	}
	return session.GetOrSetConn(upstream.cfg.Name, conn), nil
}
