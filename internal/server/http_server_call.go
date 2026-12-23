package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/daemon"
	"github.com/getfusi/mini/internal/invoke"
	"github.com/getfusi/mini/internal/transport"
)

func (s *Server) serveCLITools(w http.ResponseWriter, r *http.Request) {
	req, u, ok := s.readCLIRequest(w, r)
	if !ok {
		return
	}
	owner, release, ok := s.cliConnOwner(w, r, u)
	if !ok {
		return
	}
	defer release()
	if !req.CallFollows {
		s.awaitFreshListing(r.Context(), u)
	} else if err := s.startOwnersServer(r.Context(), u, owner); err != nil {
		s.writeCLIError(w, u, err)
		return
	}
	u.mu.RLock()
	tools := u.toolDefs
	u.mu.RUnlock()
	json.NewEncoder(w).Encode(tools) //nolint:errcheck // A failed write has no fallback.
}

func (s *Server) startOwnersServer(ctx context.Context, u *upstreamServer, owner *Session) error {
	if owner == nil {
		return nil
	}
	call := invoke.ToolCall{Server: u.cfg, ConfigDir: s.configDir}
	return invoke.WithinStartTimeout(ctx, call, func(ctx context.Context) error {
		_, err := s.getOrDialSessionConn(ctx, u, owner)
		return err
	})
}

func (s *Server) awaitFreshListing(ctx context.Context, u *upstreamServer) {
	wait, cancel := context.WithTimeout(ctx, discoveryWait)
	defer cancel()
	s.awaitFreshToolLists(wait, []*upstreamServer{u})
}

func (s *Server) serveCLICall(w http.ResponseWriter, r *http.Request) {
	req, u, ok := s.readCLIRequest(w, r)
	if !ok {
		return
	}
	owner, release, ok := s.cliConnOwner(w, r, u)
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
	s.dispatchCLICall(w, r, cliCall{upstream: u, owner: owner, conn: conn, call: *req.Call})
}

type cliCall struct {
	upstream *upstreamServer
	owner    *Session
	conn     transport.Connection
	call     transport.ToolCallParams
}

func (s *Server) dispatchCLICall(w http.ResponseWriter, r *http.Request, p cliCall) {
	u, owner, conn := p.upstream, p.owner, p.conn
	raw, err := u.callTool(r.Context(), conn, p.call)
	if needsReconnect(err) {
		if owner == nil {
			s.reconnect(u)
		} else {
			s.evictAndCloseOwnedConn(dispatchParams{Upstream: u, connOwner: owner}, conn, err)
		}
	}
	if raw == nil && err != nil {
		failure := s.cliCallError(u, err)
		if cliCallMayHaveRun(err) {
			failure.Message += "; the call may have run, so check before you repeat it"
		}
		s.writeCLICallError(w, failure)
		return
	}
	w.Write(raw) //nolint:errcheck // A failed write has no fallback.
}

func (s *Server) cliConnOwner(w http.ResponseWriter, r *http.Request, u *upstreamServer) (*Session, func(), bool) {
	if u.cfg.IsHTTPTransport() {
		return nil, func() {}, true
	}
	chat := newSession(s.clock)
	chat.setServerFolder(r.Header.Get(daemon.FolderHeader))
	if isForbidden(chat.serverFolder) {
		http.Error(w, "folder unavailable; connect directly", http.StatusConflict)
		return nil, nil, false
	}
	owner, release := s.separateConnOwner(u.cfg, chat)
	return owner, release, true
}

func (s *Server) writeCLIError(w http.ResponseWriter, u *upstreamServer, err error) {
	s.writeCLICallError(w, s.cliCallError(u, err))
}

func (s *Server) writeCLICallError(w http.ResponseWriter, body daemon.ServerCallError) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusUnprocessableEntity)
	json.NewEncoder(w).Encode(body) //nolint:errcheck // a failed write has no one left to tell
}

func (s *Server) readCLIRequest(w http.ResponseWriter, r *http.Request) (daemon.ServerRequest, *upstreamServer, bool) {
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
	return s.findRequestedServer(w, r, req)
}

func (s *Server) findRequestedServer(
	w http.ResponseWriter,
	r *http.Request,
	req daemon.ServerRequest,
) (daemon.ServerRequest, *upstreamServer, bool) {
	u := s.upstreams.get(req.Server)
	if r.URL.Path == daemon.ServerToolsPath && s.hasSettings(u, req.Settings) {
		s.waitForFirstConnect(r.Context(), u)
	}
	if u == nil || !s.isConnectedWithSettings(u, req.Settings) {
		http.Error(w, "not connected with those settings", http.StatusConflict)
		return req, nil, false
	}
	return req, u, true
}

func (s *Server) isConnectedWithSettings(u *upstreamServer, settings string) bool {
	if conn := u.currentConn(); conn != nil && closedConnection(conn) {
		s.reconnect(u)
		return false
	}
	return u.cfg.SessionMode != config.SessionModePerSession && s.hasSettings(u, settings) &&
		u.currentConn() != nil &&
		!u.isOpenLoopRunning() &&
		u.startupState(s.clock.Now()).phase() == phaseConnected
}

func (s *Server) hasSettings(u *upstreamServer, settings string) bool {
	if u == nil {
		return false
	}
	running, err := u.savedSettings().ConnectionHash(u.cfg.AgentAdded && !s.cfg.DangerousAllowPrivateURLs)
	return err == nil && running == settings
}

func (s *Server) waitForFirstConnect(ctx context.Context, u *upstreamServer) {
	for waited := false; ; waited = true {
		// Two connects at once would both renew a login that is due.
		changed, now := s.startupChanged.wait(), s.clock.Now()
		connecting := u.isFirstConnecting(now) || waited && u.isFinishingConnect(now)
		if !connecting {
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

func (u *upstreamServer) isFirstConnecting(now time.Time) bool {
	u.mu.RLock()
	defer u.mu.RUnlock()
	return !u.group.Stopped() && u.lastConnectErr == nil && u.startupStateLocked(now).phase() == phaseConnecting
}

func (u *upstreamServer) isFinishingConnect(now time.Time) bool {
	u.mu.RLock()
	defer u.mu.RUnlock()
	return !u.group.Stopped() && u.ready && u.openLoopRunning && now.Before(u.windowEnd())
}

func (s *Server) cliCallError(u *upstreamServer, err error) daemon.ServerCallError {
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

func cliCallMayHaveRun(err error) bool {
	var status *transport.HTTPStatusError
	return transport.IsConnectionError(err) && !daemon.IsDialError(err) &&
		(!errors.As(err, &status) || status.StatusCode < 400 || status.StatusCode >= 500)
}
