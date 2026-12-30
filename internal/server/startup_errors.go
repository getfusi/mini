package server

import (
	"github.com/getfusi/mini/internal/registry"
	"github.com/getfusi/mini/internal/response"
)

// A missing tool on a configured server that isn't connected reports the server's state instead of
// not_found, so the agent can tell "wait", "ask the user" and "doesn't exist" apart.
type errServerNotReady struct{ env *response.Envelope }

func (e errServerNotReady) Error() string { return e.env.Message }

func (s *Server) lookupTool(server, tool string) (*registry.ToolEntry, error) {
	// State first: a server is marked ready only after its tools are registered, so a server that
	// becomes ready in between is found by the lookup instead of reported as not_found.
	if env, notReady := s.serverNotReadyError(server); notReady {
		return nil, errServerNotReady{env}
	}
	return s.reg.Lookup(toolFullName(server, tool))
}

func (s *Server) serverNotReadyError(server string) (*response.Envelope, bool) {
	u := s.upstreams.get(server)
	if u == nil {
		return nil, false
	}
	state := s.startupStateWithLogin(u, s.clock.Now())
	if state.phase() == phaseConnected {
		return nil, false
	}
	return response.BuildError(response.BuildErrorParams{
		Code: state.errorCode(), Message: state.reason(server), Retryable: state.retryable(), Action: state.action(),
	}), true
}

func (st startupState) errorCode() string {
	switch st.status.(type) {
	case connectedStatus:
		return ""
	case connectingStatus:
		return "server_starting"
	case delayedStatus:
		return "server_delayed"
	case needsLoginStatus:
		return "server_needs_login"
	case needsTokenStatus:
		return "server_needs_token"
	case needsEnvStatus:
		return "server_needs_env"
	case notTrustedStatus:
		return "server_not_trusted"
	}
	return "server_failed"
}

func (st startupState) retryable() bool {
	switch st.status.(type) {
	case connectingStatus, delayedStatus:
		return true
	case connectedStatus, needsLoginStatus, needsTokenStatus, needsEnvStatus, notTrustedStatus:
		return false
	}
	return false
}

func (st startupState) action() string {
	switch status := st.status.(type) {
	case needsLoginStatus:
		if status.stage != loginNone || status.portHolderStage != loginNone {
			return ""
		}
		return "login"
	case connectedStatus, connectingStatus, delayedStatus, needsTokenStatus, needsEnvStatus, notTrustedStatus:
		return ""
	}
	return ""
}
