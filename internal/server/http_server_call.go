package server

import (
	"cmp"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/daemon"
	"github.com/getfusi/mini/internal/invoke"
	"github.com/getfusi/mini/internal/transport"
)

func (s *Server) serveCLIPrepare(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.readCLIRequest(w, r)
	if !ok {
		return
	}
	owner, release, ok := s.folderOwnerForCLI(w, r, u)
	if !ok {
		return
	}
	defer release()
	if owner == nil {
		return
	}
	if err := s.startServerFor(r.Context(), u, owner); err != nil {
		s.writeCLICallError(w, s.cliCallError(u, err))
	}
}

func (s *Server) serveCLITools(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.readCLIRequest(w, r)
	if !ok {
		return
	}
	owner, release, ok := s.folderOwnerForCLI(w, r, u)
	if !ok {
		return
	}
	defer release()
	c := runningConn(u, owner)
	if c.conn == nil {
		http.Error(w, "not connected", http.StatusConflict)
		return
	}
	list, err := invoke.ListToolsOrExplain(r.Context(), c.conn, invoke.DialParams{
		Logger: s.logger, Config: s.cfg, Server: u.cfg, ConfigDir: s.configDir,
	})
	if err != nil {
		s.recoverConn(c, err)
		s.writeCLICallError(w, s.cliCallError(u, err))
		return
	}
	json.NewEncoder(w).Encode(list.Tools) //nolint:errcheck // A failed write has no fallback.
}

func runningConn(u *upstreamServer, owner *Session) connCall {
	if owner != nil {
		if conn := owner.Conn(u); conn != nil && !closedConnection(conn) {
			return connCall{upstream: u, connOwner: owner, conn: conn}
		}
	}
	return connCall{upstream: u, conn: u.currentConn()}
}

func (s *Server) serveCLICall(w http.ResponseWriter, r *http.Request) {
	req, u, ok := s.readCLIRequest(w, r)
	if !ok {
		return
	}
	owner, release, ok := s.folderOwnerForCLI(w, r, u)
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
	s.dispatchCLICall(w, r, connCall{upstream: u, connOwner: owner, conn: conn, call: *req.Call})
}

func (s *Server) dispatchCLICall(w http.ResponseWriter, r *http.Request, c connCall) {
	raw, err := s.callThenRecover(r.Context(), c)
	if raw == nil && err != nil {
		failure := s.cliCallError(c.upstream, err)
		if cliCallMayHaveRun(err) {
			failure.Message += "; the call may have run, so check before you repeat it"
		}
		s.writeCLICallError(w, failure)
		return
	}
	w.Write(raw) //nolint:errcheck // A failed write has no fallback.
}

func (s *Server) folderOwnerForCLI(w http.ResponseWriter, r *http.Request, u *upstreamServer) (*Session, func(), bool) {
	if !runsPerFolder(u.cfg) {
		return nil, func() {}, true
	}
	chat, err := s.folderCallSession(serverFolderFromHeader(r.Header.Get(daemon.FolderHeader)))
	if err != nil {
		http.Error(w, "folder unavailable; connect directly", http.StatusConflict)
		return nil, nil, false
	}
	owner, release := s.separateConnOwner(u, chat)
	return owner, release, true
}

func (s *Server) folderCallSession(folder string) (*Session, error) {
	if folder != "" && isForbidden(folder) {
		return nil, fs.ErrPermission
	}
	session := newSession(s.clock)
	if folder != "" {
		session.rememberServerFolder(serverFolderAt(folder))
	}
	return session, nil
}

func (s *Server) writeCLICallError(w http.ResponseWriter, body daemon.ServerCallError) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusUnprocessableEntity)
	json.NewEncoder(w).Encode(body) //nolint:errcheck // a failed write has no one left to tell
}

func (s *Server) readCLIRequest(
	w http.ResponseWriter,
	r *http.Request,
) (daemon.ServerToolRequest, *upstreamServer, bool) {
	var req daemon.ServerToolRequest
	if !s.admitLocalRequest(w, r) {
		return req, nil, false
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "use POST", http.StatusMethodNotAllowed)
		return req, nil, false
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, transport.MaxMessageBytes))
	dec.UseNumber()
	if err := dec.Decode(&req); err != nil {
		http.Error(w, "invalid request; try again", http.StatusBadRequest)
		return req, nil, false
	}
	u, ok := s.findRequestedServer(w, r, req)
	return req, u, ok
}

func (s *Server) findRequestedServer(
	w http.ResponseWriter,
	r *http.Request,
	req daemon.ServerToolRequest,
) (*upstreamServer, bool) {
	if u := s.upstreams.get(req.Server); u != nil {
		if r.URL.Path != daemon.ServerCallPath && s.hasSettings(u, req.SettingsHash) {
			s.waitForFirstConnect(r.Context(), u)
		}
		s.reconnectIfClosed(u)
		if s.isConnectedWithSettings(u, req.SettingsHash) {
			return u, true
		}
	}
	http.Error(w, "not connected with those settings", http.StatusConflict)
	return nil, false
}

func (s *Server) reconnectIfClosed(u *upstreamServer) {
	if conn := u.currentConn(); conn != nil && closedConnection(conn) {
		s.reconnect(u)
	}
}

func (s *Server) isConnectedWithSettings(u *upstreamServer, settingsHash string) bool {
	conn := u.currentConn()
	return u.cfg.SessionMode != config.SessionModePerSession && s.hasSettings(u, settingsHash) &&
		conn != nil && !closedConnection(conn) &&
		!u.isOpenLoopRunning() &&
		u.startupState(s.clock.Now()).phase() == phaseConnected
}

func (s *Server) hasSettings(u *upstreamServer, settingsHash string) bool {
	running, err := u.savedSettings().ConnectionHash(u.cfg.AgentAdded && !s.cfg.DangerousAllowPrivateURLs)
	return err == nil && running == settingsHash
}

func (s *Server) cliCallError(u *upstreamServer, err error) daemon.ServerCallError {
	if transport.IsDialError(err) {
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
	return transport.IsConnectionError(err) && !transport.IsDialError(err) &&
		(!errors.As(err, &status) || status.StatusCode < 400 || status.StatusCode >= 500)
}
