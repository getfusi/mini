package server

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/registry"
)

// anyTool is the projections key for the rule of every tool without its own.
const anyTool = "*"

// toolNames translates between the names agents use for one server's tools and the server's own.
type toolNames struct {
	server string
	// known is false until the server has listed its tools.
	known   bool
	listed  []string
	entries []*registry.ToolEntry
	// aliased maps a server's tool to the alias agents see, for tools that have one.
	aliased map[string]string
}

func (s *Server) toolNames(server string, file *config.ServerConfig) toolNames {
	n := toolNames{server: server, aliased: make(map[string]string)}
	if u := s.upstreams.get(server); u != nil {
		n.listed, n.known = u.listedTools()
	}
	if n.known {
		n.entries = s.reg.ServerTools(server)
		for _, e := range n.entries {
			if e.ToolName.Alias != "" {
				n.aliased[e.ToolName.UpstreamName] = e.ToolName.Alias
			}
		}
		return n
	}
	tools := slices.Collect(maps.Keys(file.Projections))
	resolution := registry.ResolveAliases(tools, config.AliasesFromProjections(file.Projections))
	for _, tool := range tools {
		if alias := resolution.AliasFor(tool); alias != "" {
			n.aliased[tool] = alias
		}
	}
	return n
}

func (n toolNames) agentName(tool string) string {
	if alias := n.aliased[tool]; alias != "" {
		return alias
	}
	return tool
}

func (n toolNames) lists(tool string) bool {
	return slices.ContainsFunc(n.entries, func(e *registry.ToolEntry) bool { return e.ToolName.UpstreamName == tool })
}

func (n toolNames) uses(name string) bool {
	return slices.ContainsFunc(n.entries, func(e *registry.ToolEntry) bool { return e.ToolName.Name() == name })
}

// resolve returns the server's own name for a tool. A name it doesn't list still resolves when the file has settings
// for it, so they can be read and removed.
func (n toolNames) resolve(name string, file *config.ServerConfig) (tool string, listed bool) {
	candidates := n.withoutPrefix(name)
	for _, c := range candidates {
		for tool, alias := range n.aliased {
			if alias == c {
				return tool, n.known
			}
		}
		if n.lists(c) {
			return c, true
		}
		if _, hasRule := file.Projections[c]; hasRule || file.Permissions.Lists(c) {
			return c, false
		}
	}
	return candidates[len(candidates)-1], false
}

// withoutPrefix tries the name as written first, because get_config's names can themselves start with the prefix.
func (n toolNames) withoutPrefix(name string) []string {
	prefix := n.server + "__"
	if tool, ok := strings.CutPrefix(name, prefix); ok {
		return []string{name, tool}
	}
	// some clients add their own prefix: mcp__mini__linear__list_issues
	if _, tool, ok := strings.Cut(name, "__"+prefix); ok {
		return []string{name, tool}
	}
	return []string{name}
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
