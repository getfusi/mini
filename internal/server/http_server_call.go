package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/daemon"
	"github.com/getfusi/mini/internal/invoke"
	"github.com/getfusi/mini/internal/transport"
)

func (s *Server) serveServerTools(w http.ResponseWriter, r *http.Request) {
	req, u, ok := s.serverRequest(w, r)
	if !ok {
		return
	}
	owner, release, ok := s.terminalOwner(w, r, u)
	if !ok {
		return
	}
	defer release()
	if err := s.prepareTerminal(
		r.Context(),
		terminalCall{upstream: u, owner: owner, prepare: req.Prepare},
	); err != nil {
		s.writeServerCallError(w, u, err)
		return
	}
	u.mu.RLock()
	tools := u.toolDefs
	u.mu.RUnlock()
	json.NewEncoder(w).Encode(tools) //nolint:errcheck // A failed write has no fallback.
}

func (s *Server) prepareTerminal(ctx context.Context, p terminalCall) error {
	if !p.prepare {
		s.awaitFreshListing(ctx, p.upstream)
		return nil
	}
	if p.owner == nil {
		return nil
	}
	call := invoke.ToolCall{Server: p.upstream.cfg, ConfigDir: s.configDir}
	return invoke.WithinStartTimeout(ctx, call, func(ctx context.Context) error {
		_, err := s.getOrDialSessionConn(ctx, p.upstream, p.owner)
		return err
	})
}

func (s *Server) awaitFreshListing(ctx context.Context, u *upstreamServer) {
	wait, cancel := context.WithTimeout(ctx, discoveryWait)
	defer cancel()
	s.awaitFreshToolLists(wait, []*upstreamServer{u})
}

func (s *Server) serveServerCall(w http.ResponseWriter, r *http.Request) {
	req, u, ok := s.serverRequest(w, r)
	if !ok {
		return
	}
	owner, release, ok := s.terminalOwner(w, r, u)
	if !ok {
		return
	}
	defer release()
	conn := u.currentConn()
	if owner != nil {
		conn = owner.Conn(u)
	}
	if req.Call == nil || conn == nil || closedConnection(conn) || u.group.Stopped() {
		http.Error(w, daemon.CallNotSent, http.StatusConflict)
		return
	}
	s.dispatchTerminalCall(w, r, terminalCall{upstream: u, owner: owner, conn: conn, call: *req.Call})
}

type terminalCall struct {
	prepare  bool
	upstream *upstreamServer
	owner    *Session
	conn     transport.Connection
	call     transport.ToolCallParams
}

func (s *Server) dispatchTerminalCall(w http.ResponseWriter, r *http.Request, p terminalCall) {
	u, owner, conn := p.upstream, p.owner, p.conn
	raw, err := u.callTool(r.Context(), conn, p.call)
	if needsReconnect(err) {
		if owner == nil {
			s.reconnect(u)
		} else {
			s.evictAndCloseOwnedConn(dispatchParams{Upstream: u, owner: owner}, conn, err)
		}
	}
	if raw == nil && err != nil {
		failure := s.terminalFailure(u, err)
		if terminalCallMayHaveRun(err) {
			failure.Message += "; the call may have run, so check before you repeat it"
		}
		s.writeTerminalFailure(w, failure)
		return
	}
	w.Write(raw) //nolint:errcheck // A failed write has no fallback.
}

func (s *Server) terminalOwner(w http.ResponseWriter, r *http.Request, u *upstreamServer) (*Session, func(), bool) {
	if u.cfg.IsHTTPTransport() {
		return nil, func() {}, true
	}
	chat := newSession(s.clock)
	chat.setFolder(r.Header.Get(daemon.FolderHeader))
	if isForbidden(chat.folder) {
		http.Error(w, "folder unavailable; connect directly", http.StatusConflict)
		return nil, nil, false
	}
	owner, release := s.connOwner(u.cfg, chat)
	return owner, release, true
}

func (s *Server) writeServerCallError(w http.ResponseWriter, u *upstreamServer, err error) {
	s.writeTerminalFailure(w, s.terminalFailure(u, err))
}

func (s *Server) writeTerminalFailure(w http.ResponseWriter, body daemon.ServerCallError) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusUnprocessableEntity)
	json.NewEncoder(w).Encode(body) //nolint:errcheck // a failed write has no one left to tell
}

func (s *Server) serverRequest(w http.ResponseWriter, r *http.Request) (daemon.ServerRequest, *upstreamServer, bool) {
	var req daemon.ServerRequest
	if !s.admitLocalRequest(w, r) {
		return req, nil, false
	}
	if r.Method != http.MethodPost {
		http.Error(w, "use POST", http.StatusMethodNotAllowed)
		return req, nil, false
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, transport.MaxMessageBytes))
	dec.UseNumber()
	if err := dec.Decode(&req); err != nil {
		http.Error(w, "invalid request; try again", http.StatusBadRequest)
		return req, nil, false
	}
	return s.matchServerRequest(w, r, req)
}

func (s *Server) matchServerRequest(
	w http.ResponseWriter,
	r *http.Request,
	req daemon.ServerRequest,
) (daemon.ServerRequest, *upstreamServer, bool) {
	u := s.upstreams.get(req.Server)
	if r.URL.Path == daemon.ServerToolsPath {
		s.waitForFirstConnect(r.Context(), u)
	}
	if u == nil || !s.servesAs(u, req.Settings) {
		http.Error(w, "not connected with those settings", http.StatusConflict)
		return req, nil, false
	}
	return req, u, true
}

func (s *Server) servesAs(u *upstreamServer, settings string) bool {
	running, err := u.savedSettings().ConnectionHash(u.cfg.AgentAdded && !s.cfg.DangerousAllowPrivateURLs)
	if conn := u.currentConn(); conn != nil && closedConnection(conn) {
		s.reconnect(u)
		return false
	}
	return u.cfg.SessionMode != config.SessionModePerSession && err == nil && running == settings &&
		u.currentConn() != nil &&
		!u.isOpenLoopRunning() &&
		u.startupState(s.clock.Now()).phase() == phaseConnected
}

func (s *Server) waitForFirstConnect(ctx context.Context, u *upstreamServer) {
	for u != nil {
		// Two connects at once would both renew a login that is due. One that already failed isn't worth waiting for.
		changed, now := s.startupChanged.wait(), s.clock.Now()
		u.mu.RLock()
		waiting := u.lastConnectErr == nil && u.startupStateLocked(now).phase() == phaseConnecting
		u.mu.RUnlock()
		if !waiting {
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

func (s *Server) terminalFailure(u *upstreamServer, err error) daemon.ServerCallError {
	if daemon.IsDialError(err) {
		err = invoke.PlainConnectError(u.cfg.URL, err)
	}
	explained := cmp.Or(invoke.LoginRemedy(invoke.LoginRemedyParams{ConfigDir: s.configDir, Server: u.cfg}, err), err)
	failure := daemon.ServerCallError{Message: transport.RedactedError(explained).Error()}
	var rpc *transport.RPCError
	if errors.As(err, &rpc) {
		failure.RPCCode = rpc.Code
	}
	return failure
}

func terminalCallMayHaveRun(err error) bool {
	var status *transport.HTTPStatusError
	return transport.IsConnectionError(err) && !daemon.IsDialError(err) &&
		(!errors.As(err, &status) || status.StatusCode < 400 || status.StatusCode >= 500)
}
