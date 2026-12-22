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
	settings := names.serverSettings(file)
	for tool, rule := range session.projectionTrials(server) {
		settings.SessionProjections[names.agentName(tool)] = rule
	}
	if p.Tool == "" {
		return settings, nil
	}
	return settings.narrowedTo(p.Tool, names)
}

func (s *Server) readServerFile(server string) (*config.ServerConfig, error) {
	file, found, err := config.LookupServer(s.configDir, server)
	switch {
	case err != nil:
		return nil, fmt.Errorf("can't read %s's settings: %w", server, err)
	case !found:
		return nil, s.unknownServer(server)
	case file.ProjectionsErr != nil:
		return nil, fmt.Errorf("can't read %s's projections: %w", server, file.ProjectionsErr.Err)
	}
	return &file, nil
}

func (n toolNames) serverSettings(file *config.ServerConfig) serverSettings {
	settings := serverSettings{
		Server:             n.server,
		NewTools:           permissionOf(file.Permissions.NewToolsMode() == config.NewToolsHidden),
		Tools:              make(map[string]toolSettings),
		SessionProjections: make(map[string]*config.ProjectionConfig),
	}
	for _, e := range n.tools {
		settings.Tools[e.ToolName.Name()] = n.toolSettings(e.ToolName.UpstreamName, file)
	}
	if file.Projections[config.AnyTool] != nil {
		settings.Tools[config.AnyTool] = n.toolSettings(config.AnyTool, file)
	}
	if !file.IsEnabled() || !n.known {
		settings.Note = n.whyUnknown(file) + "; this is what its file says"
	}
	return settings
}

func (n toolNames) whyUnknown(file *config.ServerConfig) string {
	if !file.IsEnabled() {
		return n.server + " is turned off (enabled: false in its file)"
	}
	return n.server + " isn't connected, so its tools aren't known yet"
}

func (n toolNames) toolSettings(tool string, file *config.ServerConfig) toolSettings {
	settings := toolSettings{Projection: file.Projections[tool]}
	e := n.find(tool)
	if e == nil {
		return settings
	}
	settings.ReadOnly = readOnlyHint(e.Def.Annotations)
	if n.known || file.Permissions.Lists(tool) {
		settings.Permission = permissionOf(file.Permissions.Hides(tool))
	}
	return settings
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

func (v serverSettings) narrowedTo(requested string, names toolNames) (serverSettings, error) {
	tool, found := names.resolve(requested)
	if names.known && !found && tool != config.AnyTool {
		return serverSettings{}, fmt.Errorf("%s has no tool %q", v.Server, requested)
	}
	name := names.agentName(tool)
	v.Tools = onlyKey(v.Tools, name)
	v.SessionProjections = onlyKey(v.SessionProjections, name)
	return v, nil
}

func onlyKey[V any](m map[string]V, key string) map[string]V {
	value, ok := m[key]
	if !ok {
		return nil
	}
	return map[string]V{key: value}
}
