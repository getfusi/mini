package server

import (
	"errors"
	"fmt"
	"io/fs"

	"github.com/getfusi/mini/internal/config"
)

func (s *Server) hideTools(p configureParams) (any, error) {
	if err := validateHideRequest(p); err != nil {
		return nil, err
	}
	name := s.savedServerName(p.ServerName)
	unlock := s.serverLocks.lock(name)
	defer unlock()

	tools, err := s.upstreamToolNames(name, p.Tools)
	if err != nil {
		return nil, err
	}
	saved, err := config.HideToolsInServerFile(config.HideToolsParams{
		ConfigDir: s.configDir, ServerName: name, Tools: tools,
	})
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("hide_tools: no server named %q; `config` action status lists them", p.ServerName)
	}
	if err != nil {
		return nil, fmt.Errorf("hide_tools: not saved: %w", err)
	}
	s.reconcileLocked(name)
	return hideReply(name, saved), nil
}

func validateHideRequest(p configureParams) error {
	if err := validateServerName(p.ServerName); err != nil {
		return err
	}
	if len(p.Tools) == 0 {
		return fmt.Errorf("hide_tools needs tools: the names of the tools to hide")
	}
	for _, tool := range p.Tools {
		if !config.ValidToolName.MatchString(tool) {
			return fmt.Errorf("invalid tool name: %q", tool)
		}
	}
	return nil
}

func (s *Server) upstreamToolNames(server string, seen []string) ([]string, error) {
	if !s.isUpstreamConnected(server) {
		return nil, fmt.Errorf("hide_tools: %s isn't connected, so its tool names can't be checked; "+
			"`config` action status says why", server)
	}
	tools := make([]string, 0, len(seen))
	for _, name := range seen {
		tool, listed := s.upstreamToolName(server, name)
		if !listed {
			return nil, fmt.Errorf("hide_tools: %s has no tool %s; `mini ls %s` lists its tools", server, name, server)
		}
		tools = append(tools, tool)
	}
	return tools, nil
}

func hideReply(server string, saved config.PermissionsConfig) map[string]any {
	key, listed := "hidden", saved.Hidden
	if saved.NewTools == config.NewToolsHidden {
		key, listed = "visible", saved.Visible
	}
	return map[string]any{
		"ok":        true,
		"server":    server,
		"new_tools": string(saved.NewToolsMode()),
		key:         append([]string{}, listed...),
	}
}
