package server

import (
	"encoding/json"
	"net/http"
	"slices"

	"github.com/getfusi/mini/internal/configui"
)

func (s *Server) serveStatus(w http.ResponseWriter, r *http.Request) {
	if !s.admitLocalRequest(w, r) {
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(s.terminalStatus()) //nolint:errcheck // a failed write has no one left to tell
}

func (s *Server) terminalStatus() configui.StatusReport {
	report := configui.StatusReport{SettingsError: s.settingsProblem(), Servers: []configui.ServerView{}}
	for _, name := range s.configuredServerNames() {
		view, ok := s.configPageView(name, false)
		if !ok {
			continue
		}
		if view.LoginRevoked {
			view.State = configui.StateNeedsAuth
		}
		if view.State == configui.StateReady {
			view.ToolCount = s.reg.ToolCount(name)
		}
		report.Servers = append(report.Servers, view)
	}
	return report
}

func (s *Server) configuredServerNames() []string {
	var names []string
	for _, u := range s.upstreams.snapshot() {
		if u.fromConfig {
			names = append(names, u.cfg.Name)
		}
	}
	slices.Sort(names)
	return names
}
