package server

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/daemon"
)

func (s *Server) serveConfigPage(w http.ResponseWriter, r *http.Request) {
	if !s.admitLocalRequest(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req daemon.ConfigPageRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&req); err != nil {
		writeConfigPageReply(w, http.StatusBadRequest, daemon.ConfigPageResponse{
			Error: "bad_request", Message: "invalid config page request: " + err.Error(),
		})
		return
	}
	folder := serverFolderFromHeader(r.Header.Get(daemon.FolderHeader))
	status, reply := s.openConfigPage(req.Server, folder) //nolint:contextcheck // the page outlives this request
	writeConfigPageReply(w, status, reply)
}

func (s *Server) openConfigPage(name, folder string) (int, daemon.ConfigPageResponse) {
	if err := validateServerName(name); err != nil {
		return http.StatusBadRequest, daemon.ConfigPageResponse{Error: "bad_request", Message: err.Error()}
	}
	name = s.savedServerName(name)
	// the file, not what runs, so a server `mini add` has just written gets its page while mini loads it
	if _, found, err := config.LookupServer(s.configDir, name); err == nil && !found {
		return http.StatusNotFound, daemon.ConfigPageResponse{
			Error:   "unknown_server",
			Message: fmt.Sprintf(`no server named %q; run "mini ls" to see your servers`, name),
		}
	}
	var url string
	if s.configPage != nil {
		url = s.configPage.Open(name, folder)
	}
	if url == "" {
		return http.StatusServiceUnavailable, daemon.ConfigPageResponse{
			Error:   "page_unavailable",
			Message: fmt.Sprintf(`couldn't open a local port for the page; run "mini config %s" again`, name),
		}
	}
	return http.StatusOK, daemon.ConfigPageResponse{URL: url}
}

func writeConfigPageReply(w http.ResponseWriter, status int, reply daemon.ConfigPageResponse) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	//nolint:errcheck // a failed write means the terminal is gone; there is no one left to tell
	json.NewEncoder(w).Encode(reply)
}
