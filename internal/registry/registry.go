package registry

import (
	"fmt"
	"log/slog"
	"maps"
	"reflect"
	"slices"
	"sync"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/transport"
)

type Registry struct {
	mu             sync.RWMutex
	tools          map[string]*ToolEntry
	disabled       map[string]*ToolEntry
	byServer       map[string][]*ToolEntry
	listingChanged bool
}

func New() *Registry {
	return &Registry{
		tools:    make(map[string]*ToolEntry),
		disabled: make(map[string]*ToolEntry),
		byServer: make(map[string][]*ToolEntry),
	}
}

type ServerParams struct {
	Name            string
	Defs            []transport.ToolDefinition
	Perm            *config.PermissionsConfig
	AliasByToolName map[string]string
}

func (r *Registry) AddServer(p ServerParams) {
	r.mu.Lock()
	defer r.mu.Unlock()
	before := r.byServer[p.Name]
	r.addServerLocked(p)
	r.recordListingChangeLocked(p.Name, before)
}

func (r *Registry) addServerLocked(p ServerParams) {
	resolution := ResolveAliases(toolDefNames(p.Defs), p.AliasByToolName)
	seen := make(map[string]bool, len(p.Defs))
	for _, def := range p.Defs {
		if !config.ValidToolName.MatchString(def.Name) {
			continue
		}
		if resolution.WasDropped(def.Name) {
			slog.Default().Warn("alias collides; using real name",
				"server", p.Name, "tool", def.Name, "alias", p.AliasByToolName[def.Name])
		}
		entry := buildEntry(entryParams{server: p.Name, def: def, alias: resolution.AliasFor(def.Name)})
		if seen[entry.FullName] {
			slog.Default().Warn("duplicate tool name from upstream; skipping", "server", p.Name, "tool", def.Name)
			continue
		}
		seen[entry.FullName] = true
		r.insertEntryLocked(p.Name, entry, p.Perm.Enables(def.Name))
	}
}

func toolDefNames(defs []transport.ToolDefinition) []string {
	names := make([]string, 0, len(defs))
	for _, def := range defs {
		names = append(names, def.Name)
	}
	return names
}

type entryParams struct {
	server string
	def    transport.ToolDefinition
	alias  string
}

func buildEntry(p entryParams) *ToolEntry {
	name := ToolName{UpstreamName: p.def.Name, Alias: p.alias}
	full := p.server + "." + name.Name()
	return &ToolEntry{
		Server:   p.server,
		ToolName: name,
		FullName: full,
		Def:      p.def,
	}
}

func (r *Registry) insertEntryLocked(server string, entry *ToolEntry, enabled bool) {
	if !enabled {
		r.disabled[entry.FullName] = entry
		return
	}
	r.tools[entry.FullName] = entry
	r.byServer[server] = append(r.byServer[server], entry)
}

func (r *Registry) RemoveServer(serverName string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	before := r.byServer[serverName]
	r.removeServerLocked(serverName)
	r.recordListingChangeLocked(serverName, before)
}

func (r *Registry) removeServerLocked(serverName string) {
	for _, e := range r.byServer[serverName] {
		delete(r.tools, e.FullName)
	}
	for key, e := range r.disabled {
		if e.Server == serverName {
			delete(r.disabled, key)
		}
	}
	delete(r.byServer, serverName)
}

// ReplaceServer atomically removes the server's existing tools and registers the
// new set. Callers outside this package must use this instead of separate Remove+Add calls to
// avoid a window where tools are absent.
func (r *Registry) ReplaceServer(p ServerParams) {
	r.mu.Lock()
	defer r.mu.Unlock()
	before := r.byServer[p.Name]
	r.removeServerLocked(p.Name)
	r.addServerLocked(p)
	r.recordListingChangeLocked(p.Name, before)
}

func (r *Registry) recordListingChangeLocked(serverName string, before []*ToolEntry) {
	if !slices.EqualFunc(before, r.byServer[serverName], sameListing) {
		r.listingChanged = true
	}
}

func sameListing(a, b *ToolEntry) bool {
	return a.FullName == b.FullName && reflect.DeepEqual(a.Def, b.Def)
}

// ConsumeListingChange reports whether the tools agents see changed since the last call, by any caller, and clears
// it.
func (r *Registry) ConsumeListingChange() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	changed := r.listingChanged
	r.listingChanged = false
	return changed
}

func (r *Registry) Lookup(fullName string) (*ToolEntry, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	e, ok := r.tools[fullName]
	if !ok {
		return nil, fmt.Errorf("tool not found: %s", fullName)
	}
	return e, nil
}

// ServerTools returns every tool the server lists, disabled ones too.
func (r *Registry) ServerTools(server string) []*ToolEntry {
	r.mu.RLock()
	defer r.mu.RUnlock()
	entries := slices.Clone(r.byServer[server])
	for _, e := range r.disabled {
		if e.Server == server {
			entries = append(entries, e)
		}
	}
	return entries
}

// AllFull keeps each server's own tool order, and sorts the servers because a list that changes between requests
// breaks the agent's prompt cache.
func (r *Registry) AllFull() []*ToolEntry {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]*ToolEntry, 0, len(r.tools))
	for _, server := range slices.Sorted(maps.Keys(r.byServer)) {
		out = append(out, r.byServer[server]...)
	}
	return out
}

func (r *Registry) ServerNames() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()

	names := make([]string, 0, len(r.byServer))
	for name := range r.byServer {
		names = append(names, name)
	}
	return names
}

func (r *Registry) ToolCount(serverName string) int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.byServer[serverName])
}
