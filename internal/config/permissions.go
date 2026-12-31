package config

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

func (p *PermissionsConfig) OrDefault() PermissionsConfig {
	if p == nil {
		return PermissionsConfig{}
	}
	return *p
}

func (p *PermissionsConfig) ForNewTools() Permission {
	if p == nil || p.NewTools == "" {
		return PermissionEnabled
	}
	return p.NewTools
}

func (p *PermissionsConfig) For(tool string) Permission {
	if name, listed := p.savedName(tool); listed {
		return p.Tools[name]
	}
	return p.ForNewTools()
}

func (p *PermissionsConfig) Enables(tool string) bool { return p.For(tool) == PermissionEnabled }

func (p *PermissionsConfig) Lists(tool string) bool {
	_, listed := p.savedName(tool)
	return listed
}

func (p *PermissionsConfig) ListedTools() []string {
	if p == nil {
		return nil
	}
	return slices.Sorted(maps.Keys(p.Tools))
}

func (p *PermissionsConfig) savedName(tool string) (name string, listed bool) {
	if p == nil {
		return tool, false
	}
	for name := range p.Tools {
		if strings.EqualFold(name, tool) {
			return name, true
		}
	}
	return tool, false
}

func (p *PermissionsConfig) Set(tool string, permission Permission) {
	// Skip it, or changing one tool would add a line for every tool the server lists.
	if p.For(tool) == permission {
		return
	}
	if p.Tools == nil {
		p.Tools = make(map[string]Permission)
	}
	name, _ := p.savedName(tool)
	p.Tools[name] = permission
}

type PermissionsUpdate struct {
	NewTools Permission
	Tools    map[string]Permission
	Remove   []string
	// ServerTools must be every tool the server lists, because one left out changes with NewTools.
	ServerTools []string
}

func (p *PermissionsConfig) Updated(u PermissionsUpdate) PermissionsConfig {
	var next PermissionsConfig
	if p != nil {
		next = PermissionsConfig{NewTools: p.NewTools, Tools: maps.Clone(p.Tools)}
	}
	if u.NewTools != "" && u.NewTools != p.ForNewTools() {
		next.NewTools = u.NewTools
	}
	for _, tool := range u.Remove {
		name, _ := next.savedName(tool)
		delete(next.Tools, name)
	}
	// Set these after the removals and new_tools, so that neither changes a tool the server lists.
	for _, tool := range u.ServerTools {
		next.Set(tool, p.For(tool))
	}
	for _, tool := range slices.Sorted(maps.Keys(u.Tools)) {
		next.Set(tool, u.Tools[tool])
	}
	return next
}

func (p *PermissionsConfig) SameAs(other *PermissionsConfig) bool {
	// Compare what each tool gets, because a line that repeats new_tools changes nothing.
	return p.ForNewTools() == other.ForNewTools() &&
		!slices.ContainsFunc(slices.Concat(p.ListedTools(), other.ListedTools()), func(tool string) bool {
			return p.For(tool) != other.For(tool)
		})
}

func (p *PermissionsConfig) DisablesAtLeast(other *PermissionsConfig) bool {
	// Merging keeps the looser permission, so it leaves other as it was only when p is never looser.
	return MergeLimits(p, other).SameAs(other)
}

func MergeLimits(a, b *PermissionsConfig) *PermissionsConfig {
	var merged PermissionsConfig
	if loosest(a.ForNewTools(), b.ForNewTools()) == PermissionDisabled {
		merged.NewTools = PermissionDisabled
	}
	for _, tool := range slices.Concat(a.ListedTools(), b.ListedTools()) {
		merged.Set(tool, loosest(a.For(tool), b.For(tool)))
	}
	if merged.SameAs(nil) {
		return nil
	}
	return &merged
}

func loosest(a, b Permission) Permission {
	if a == PermissionEnabled {
		return a
	}
	return b
}

func (p *PermissionsConfig) validate() error {
	if p == nil {
		return nil
	}
	if p.NewTools != "" && !p.NewTools.Valid() {
		return fmt.Errorf("new_tools must be %s", PermissionChoices())
	}
	seen := make(map[string]string)
	for _, tool := range p.ListedTools() {
		if !p.Tools[tool].Valid() {
			return badToolPermission(tool)
		}
		if other, twice := seen[strings.ToLower(tool)]; twice {
			return fmt.Errorf("tools has both %s and %s, which are the same tool; keep one", other, tool)
		}
		seen[strings.ToLower(tool)] = tool
	}
	return nil
}

func badToolPermission(tool string) error {
	if !ValidToolName.MatchString(tool) {
		return fmt.Errorf("each line under tools must be a tool name, a colon, a space and %s", PermissionChoices())
	}
	return fmt.Errorf("tools.%s must be %s", tool, PermissionChoices())
}
