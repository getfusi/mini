package server

import (
	"errors"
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

func (s *Server) savedServerName(name string) string {
	if u := s.upstreams.get(name); u != nil {
		return u.cfg.Name
	}
	if file, err := config.FindServerFile(s.configDir, name); err == nil {
		return file.SavedName
	}
	return name
}

func (s *Server) configuredServer(action, name string) (string, error) {
	if name == "" {
		return "", fmt.Errorf("%s needs server, the name of one; %s", action, s.serverChoices())
	}
	if err := validateServerName(name); err != nil {
		return "", err
	}
	saved := s.savedServerName(name)
	if s.isKnownServer(saved) {
		return saved, nil
	}
	if _, err := config.FindServerFile(s.configDir, saved); err != nil {
		return "", s.unknownServer(name)
	}
	return saved, nil
}

func (s *Server) unknownServer(name string) error {
	return errors.New("no server is named " + name + "; " + s.serverChoices())
}

func (s *Server) serverChoices() string {
	names, err := s.namesToApply()
	if err != nil || len(names) == 0 {
		return "none are set up"
	}
	return "the configured ones are " + strings.Join(names, ", ")
}
