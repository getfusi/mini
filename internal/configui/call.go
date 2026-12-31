package configui

import (
	"encoding/json"
	"errors"
	"net/http"
)

type CallRequest struct {
	// The link binds the server and folder so browser input can't override them.
	Server string `json:"-"`
	Folder string `json:"-"`
	// Tool is the upstream's own name, as the page lists it, not an agent's alias.
	Tool      string          `json:"tool"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
}

// CallResult is what the upstream returned and what an agent would have got for it.
type CallResult struct {
	Raw         json.RawMessage `json:"raw"`
	Agent       json.RawMessage `json:"agent"`
	RawTokens   int             `json:"raw_tokens"`
	AgentTokens int             `json:"agent_tokens"`
}

var (
	ErrUnknownTool  = errors.New("unknown tool")
	ErrBadArguments = errors.New("invalid arguments")
)

func (m *Manager) serveCall(w http.ResponseWriter, r *http.Request, s session) {
	var req CallRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeError(w, apiError{http.StatusBadRequest, "bad_request", "invalid call request"})
		return
	}
	req.Server, req.Folder = s.server, s.folder
	result, err := m.backend.Call(r.Context(), req)
	switch {
	case errors.Is(err, ErrUnknownServer), errors.Is(err, ErrUnknownTool):
		writeError(w, apiError{http.StatusNotFound, "not_found", err.Error()})
	case errors.Is(err, ErrBadArguments):
		writeError(w, apiError{http.StatusBadRequest, "bad_request", err.Error()})
	case err != nil:
		writeError(w, apiError{http.StatusBadGateway, "call_failed", err.Error()})
	default:
		writeJSON(w, http.StatusOK, result)
	}
}
