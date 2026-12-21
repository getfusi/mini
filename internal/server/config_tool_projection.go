package server

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/registry"
)

type projectionRules struct {
	Session *config.ProjectionConfig `json:"session,omitempty"`
	Server  *config.ProjectionConfig `json:"server,omitempty"`
}

func (s *Server) rulesFor(server, tool string, session *Session) projectionRules {
	return projectionRules{
		Session: session.Projection(toolFullName(server, tool)),
		Server:  s.projections.exactRule(server, tool),
	}
}

func (s *Server) getProjection(session *Session, p configureParams) (any, error) {
	if err := validateProjectionTarget(p); err != nil {
		return nil, err
	}
	p.ServerName = s.savedServerName(p.ServerName)
	if !s.isKnownServer(p.ServerName) {
		return nil, fmt.Errorf("unknown server %q", p.ServerName)
	}
	tool, listed := s.upstreamToolName(p.ServerName, p.Tool)
	rules := s.rulesFor(p.ServerName, tool, session)
	if !listed && rules.Session == nil && rules.Server == nil && s.isUpstreamConnected(p.ServerName) {
		return nil, fmt.Errorf("server %q has no tool %q", p.ServerName, p.Tool)
	}
	return map[string]any{"tool": toolFullName(p.ServerName, p.Tool), "rules": rules}, nil
}

func (s *Server) upstreamToolName(server, seenTool string) (tool string, listed bool) {
	cuts := prefixCuts(server, seenTool)
	// cuts first because a client sends mini's advertised name; trying the name as written first would pick a tool literally named server__x
	for _, candidate := range append(cuts, seenTool) {
		if tool, ok := s.listedUpstreamTool(server, candidate); ok {
			return tool, true
		}
	}
	if len(cuts) > 0 {
		return cuts[len(cuts)-1], false
	}
	return seenTool, false
}

func (s *Server) listedUpstreamTool(server, candidate string) (string, bool) {
	if entry, ok := s.reg.LookupWithHidden(toolFullName(server, candidate)); ok {
		return entry.ToolName.UpstreamName, true
	}
	if s.isUpstreamConnected(server) {
		return "", false
	}
	return s.toolForAlias(server, candidate)
}

func prefixCuts(server, name string) []string {
	prefix := strings.ToLower(server) + "__"
	lower := strings.ToLower(name)
	var cuts []string
	for offset := 0; ; {
		i := strings.Index(lower[offset:], prefix)
		if i < 0 {
			return cuts
		}
		offset += i + len(prefix)
		cuts = append(cuts, name[offset:])
	}
}

func (s *Server) toolForAlias(server, alias string) (string, bool) {
	tools, aliases := s.configuredAliases(server)
	resolution := registry.ResolveAliases(tools, aliases)
	for _, tool := range tools {
		if resolution.AliasFor(tool) == alias {
			return tool, true
		}
	}
	return "", false
}

func (s *Server) configuredAliases(server string) ([]string, map[string]string) {
	rules := s.projections.snapshot(server)
	return slices.Collect(maps.Keys(rules)), config.AliasesFromProjections(rules)
}

func (s *Server) setProjection(session *Session, p configureParams) (any, error) {
	if err := validateProjectionTarget(p); err != nil {
		return nil, err
	}
	if err := config.ValidateProjection(p.Projection); err != nil {
		return nil, err
	}
	p.ServerName = s.savedServerName(p.ServerName)
	visibleTool := p.Tool
	p.Tool, _ = s.upstreamToolName(p.ServerName, p.Tool)
	if p.SessionOnly {
		return s.setSessionProjection(session, p, visibleTool), nil
	}
	return s.setServerProjection(p)
}

func validateProjectionTarget(p configureParams) error {
	if p.Tool == "" {
		return fmt.Errorf("tool is required for %s", p.Action)
	}
	if err := validateServerName(p.ServerName); err != nil {
		return err
	}
	if !config.ValidToolName.MatchString(p.Tool) {
		return fmt.Errorf("invalid tool name: %q", p.Tool)
	}
	return nil
}

func (s *Server) setSessionProjection(session *Session, p configureParams, visibleTool string) any {
	fullName := toolFullName(p.ServerName, p.Tool)
	session.SetProjection(fullName, p.Projection)
	return map[string]any{"ok": true, "scope": "session", "tool": toolFullName(p.ServerName, visibleTool)}
}

func (s *Server) setServerProjection(p configureParams) (any, error) {
	unlock := s.serverLocks.lock(p.ServerName)
	defer unlock()

	projection, err := config.SaveServerProjection(config.ServerProjectionParams{
		ConfigDir: s.configDir, ServerName: p.ServerName, Tool: p.Tool, Projection: p.Projection,
	})
	if err != nil {
		return nil, fmt.Errorf(
			"set_projection: not saved: %w; pass session_only:true to apply it to this session only",
			err,
		)
	}
	s.projections.set(p.ServerName, p.Tool, projection)
	s.republishServerTools(p.ServerName)
	tool := toolFullName(p.ServerName, s.toolNameAgentsSee(p.ServerName, p.Tool, projection))
	return map[string]any{"ok": true, "scope": "server", "tool": tool}, nil
}

func (s *Server) toolNameAgentsSee(server, upstreamTool string, rule *config.ProjectionConfig) string {
	if name, listed := s.reg.ListedToolName(server, upstreamTool); listed {
		return name
	}
	if rule != nil && rule.Alias != "" {
		return rule.Alias
	}
	return upstreamTool
}
