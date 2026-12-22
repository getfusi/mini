package server

import (
	"encoding/json"
	"fmt"

	"github.com/getfusi/mini/internal/config"
)

// serverSettings lists what agents may read of a server's file. The rest, such as its URL, headers and env, can hold
// secrets.
type serverSettings struct {
	Server             string                              `json:"server"`
	NewTools           toolPermission                      `json:"new_tools,omitempty"`
	Tools              map[string]toolSettings             `json:"tools,omitempty"`
	SessionProjections map[string]*config.ProjectionConfig `json:"session_projections,omitempty"`
	Note               string                              `json:"note,omitempty"`
}

type toolSettings struct {
	Permission toolPermission           `json:"permission,omitempty"`
	ReadOnly   *bool                    `json:"read_only,omitempty"`
	Projection *config.ProjectionConfig `json:"projection,omitempty"`
}

func (s *Server) getConfig(session *Session, p configureParams) (any, error) {
	server, err := s.configuredServer(p.Action, p.ServerName)
	if err != nil {
		return nil, err
	}
	file, err := s.readServerFile(server)
	if err != nil {
		return nil, err
	}
	names := s.toolNames(server, file)
	settings := serverSettings{
		Server:             server,
		NewTools:           permissionOf(file.Permissions.NewToolsMode() == config.NewToolsHidden),
		Tools:              settingsByTool(names, file),
		SessionProjections: make(map[string]*config.ProjectionConfig),
	}
	for tool, rule := range session.serverProjections(server) {
		settings.SessionProjections[names.agentName(tool)] = rule
	}
	if !names.known {
		settings.Note = server + " isn't connected, so its tools aren't known yet; this is what its file says"
	}
	if p.Tool == "" {
		return settings, nil
	}
	return settings.only(p.Tool, names, file)
}

func (s *Server) readServerFile(server string) (*config.ServerConfig, error) {
	file, found, err := config.LookupServer(s.configDir, server)
	switch {
	case err != nil:
		return nil, fmt.Errorf("can't read %s's settings: %w", server, config.SafeLoadError(err))
	case !found:
		return nil, s.unknownServer(server)
	case file.ProjectionsErr != nil:
		return nil, fmt.Errorf("can't read %s's projections: %w", server, file.ProjectionsErr.Err)
	}
	return &file, nil
}

func settingsByTool(names toolNames, file *config.ServerConfig) map[string]toolSettings {
	tools := make(map[string]toolSettings)
	for _, e := range names.entries {
		tool := e.ToolName.UpstreamName
		tools[e.ToolName.Name()] = toolSettings{
			Permission: permissionOf(file.Permissions.Hides(tool)),
			ReadOnly:   readOnlyHint(e.Def.Annotations),
			Projection: file.Projections[tool],
		}
	}
	addUnlistedTools(tools, names, file)
	return tools
}

func addUnlistedTools(tools map[string]toolSettings, names toolNames, file *config.ServerConfig) {
	for tool, rule := range file.Projections {
		if rule == nil || names.lists(tool) {
			continue
		}
		// A listed tool can have this one's name as its alias, and that name then means the listed tool.
		if name := names.agentName(tool); !names.uses(name) {
			tools[name] = toolSettings{Projection: rule}
		}
	}
	for _, tool := range file.Permissions.Listed() {
		name := names.agentName(tool)
		if names.lists(tool) || names.uses(name) {
			continue
		}
		unlisted := tools[name]
		unlisted.Permission = permissionOf(file.Permissions.Hides(tool))
		tools[name] = unlisted
	}
}

func readOnlyHint(annotations json.RawMessage) *bool {
	var hints struct {
		ReadOnly *bool `json:"readOnlyHint"`
	}
	if err := json.Unmarshal(annotations, &hints); err != nil {
		return nil
	}
	return hints.ReadOnly
}

func (v serverSettings) only(requested string, names toolNames, file *config.ServerConfig) (any, error) {
	tool, _ := names.resolve(requested, file)
	name := names.agentName(tool)
	settings, hasSettings := v.Tools[name]
	trial, hasTrial := v.SessionProjections[name]
	if !hasSettings && !hasTrial && names.known && tool != anyTool {
		return nil, fmt.Errorf("%s has no tool %q", v.Server, requested)
	}
	v.Tools, v.SessionProjections = nil, nil
	if hasSettings {
		v.Tools = map[string]toolSettings{name: settings}
	}
	if hasTrial {
		v.SessionProjections = map[string]*config.ProjectionConfig{name: trial}
	}
	return v, nil
}
