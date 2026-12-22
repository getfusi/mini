package server

import (
	"maps"
	"slices"
	"strings"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/registry"
)

// toolNames translates between the names agents use for one server's tools and the server's own.
type toolNames struct {
	server string
	// known is false until the server has listed its tools; until then, tools holds the ones its file names.
	known bool
	tools []*registry.ToolEntry
}

func (s *Server) toolNames(server string, file *config.ServerConfig) toolNames {
	if u := s.upstreams.get(server); u != nil {
		if tools, known := u.listedTools(s.reg); known {
			return toolNames{server: server, known: true, tools: tools}
		}
	}
	return toolNames{server: server, tools: toolsInFile(file)}
}

func toolsInFile(file *config.ServerConfig) []*registry.ToolEntry {
	names := namesInFile(file)
	aliases := registry.ResolveAliases(names, config.AliasesFromProjections(file.Projections))
	tools := make([]*registry.ToolEntry, len(names))
	for i, name := range names {
		tools[i] = &registry.ToolEntry{
			ToolName: registry.ToolName{UpstreamName: name, Alias: aliases.AliasFor(name)},
		}
	}
	return tools
}

func namesInFile(file *config.ServerConfig) []string {
	names := slices.Sorted(maps.Keys(file.Projections))
	for _, name := range file.Permissions.Listed() {
		if !slices.ContainsFunc(names, func(n string) bool { return strings.EqualFold(n, name) }) {
			names = append(names, name)
		}
	}
	return slices.DeleteFunc(names, func(name string) bool { return !config.ValidToolName.MatchString(name) })
}

func (n toolNames) upstreamNames() []string {
	names := make([]string, len(n.tools))
	for i, e := range n.tools {
		names[i] = e.ToolName.UpstreamName
	}
	slices.Sort(names)
	return names
}

// find takes either of a tool's names. An alias never matches another tool's name: the registry drops one that would.
func (n toolNames) find(name string) *registry.ToolEntry {
	i := slices.IndexFunc(n.tools, func(e *registry.ToolEntry) bool {
		return e.ToolName.Name() == name || e.ToolName.UpstreamName == name
	})
	if i < 0 {
		return nil
	}
	return n.tools[i]
}

func (n toolNames) hasInAnotherCase(name string) bool {
	return slices.ContainsFunc(n.tools, func(e *registry.ToolEntry) bool {
		return e.ToolName.UpstreamName != name && strings.EqualFold(e.ToolName.UpstreamName, name)
	})
}

func (n toolNames) agentName(tool string) string {
	if e := n.find(tool); e != nil {
		return e.ToolName.Name()
	}
	return tool
}

// resolve returns the server's own name for a tool, and whether tools has it.
func (n toolNames) resolve(requested string) (tool string, found bool) {
	candidates := n.withoutPrefix(requested)
	for _, c := range candidates {
		if e := n.find(c); e != nil {
			return e.ToolName.UpstreamName, true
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
