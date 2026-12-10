package server

import (
	"fmt"
	"strings"

	"github.com/getfusi/mini/internal/config"
)

func toolFullName(server, tool string) string { return server + "." + tool }

func validateServerName(name string) error {
	if !config.ValidServerName.MatchString(name) {
		return fmt.Errorf("invalid server name: %q", name)
	}
	return nil
}

func nameKey(name string) string { return strings.ToLower(name) }

func (s *Server) savedServerName(name string) string {
	if u := s.upstreams.get(name); u != nil {
		return u.cfg.Name
	}
	if file, err := config.FindServerFile(s.configDir, name); err == nil {
		return file.SavedName
	}
	return name
}
