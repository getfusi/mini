package config

import (
	"fmt"
	"slices"
	"strings"
)

func (p *PermissionsConfig) Hides(toolName string) bool {
	if p == nil {
		return false
	}
	if p.NewToolsMode() == NewToolsHidden {
		return !containsFold(p.Visible, toolName)
	}
	return containsFold(p.Hidden, toolName)
}

// HidesAtLeast reports whether p hides every tool other hides, whatever tools the server lists.
func (p *PermissionsConfig) HidesAtLeast(other *PermissionsConfig) bool {
	if other.NewToolsMode() == NewToolsHidden {
		return p.NewToolsMode() == NewToolsHidden && !slices.ContainsFunc(p.Visible, other.Hides)
	}
	return !slices.ContainsFunc(other.Listed(), func(tool string) bool { return !p.Hides(tool) })
}

// MergeLimits combines two tool limits into one that shows every tool either shows.
func MergeLimits(a, b *PermissionsConfig) *PermissionsConfig {
	if !a.limitsTools() || !b.limitsTools() {
		return nil
	}
	aAllows, bAllows := a.NewToolsMode() == NewToolsHidden, b.NewToolsMode() == NewToolsHidden
	switch {
	case aAllows && bAllows:
		return &PermissionsConfig{NewTools: NewToolsHidden, Visible: unionFold(a.Visible, b.Visible)}
	case aAllows:
		return hidingOnly(subtractFold(b.Hidden, a.Visible))
	case bAllows:
		return hidingOnly(subtractFold(a.Hidden, b.Visible))
	}
	return hidingOnly(intersectFold(a.Hidden, b.Hidden))
}

func (p *PermissionsConfig) limitsTools() bool {
	return p.NewToolsMode() == NewToolsHidden || len(p.Listed()) > 0
}

func hidingOnly(hidden []string) *PermissionsConfig {
	if len(hidden) == 0 {
		return nil
	}
	return &PermissionsConfig{Hidden: hidden}
}

func unionFold(a, b []string) []string {
	var out []string
	for _, name := range slices.Concat(a, b) {
		if !containsFold(out, name) {
			out = append(out, name)
		}
	}
	return out
}

func intersectFold(a, b []string) []string {
	return unionFold(slices.DeleteFunc(slices.Clone(a), func(name string) bool { return !containsFold(b, name) }), nil)
}

func subtractFold(a, b []string) []string {
	return unionFold(slices.DeleteFunc(slices.Clone(a), func(name string) bool { return containsFold(b, name) }), nil)
}

func (p *PermissionsConfig) NewToolsMode() NewTools {
	if p == nil || p.NewTools == "" {
		return NewToolsVisible
	}
	return p.NewTools
}

// Listed is the list NewToolsMode reads: hidden names by default, visible names under new_tools: hidden.
func (p *PermissionsConfig) Listed() []string {
	if p == nil {
		return nil
	}
	if p.NewToolsMode() == NewToolsHidden {
		return p.Visible
	}
	return p.Hidden
}

// AfterHiding returns the mode and list with tools hidden.
func (p *PermissionsConfig) AfterHiding(tools []string) (NewTools, []string) {
	if p.NewToolsMode() == NewToolsHidden {
		return NewToolsHidden, subtractFold(p.Listed(), tools)
	}
	return NewToolsVisible, unionFold(p.Listed(), tools)
}

func (p *PermissionsConfig) validate() error {
	if p == nil {
		return nil
	}
	switch p.NewToolsMode() {
	case NewToolsVisible:
		if len(p.Visible) > 0 {
			return fmt.Errorf("visible lists the only tools agents see, so it needs new_tools: hidden; " +
				"to hide some tools and show the rest, list them under hidden instead")
		}
	case NewToolsHidden:
		if len(p.Hidden) > 0 {
			return fmt.Errorf("new_tools: hidden shows only the tools under visible, so hidden can't be used with it")
		}
	default:
		return fmt.Errorf("new_tools is %q; use visible or hidden", p.NewTools)
	}
	return nil
}

func containsFold(names []string, name string) bool {
	return slices.ContainsFunc(names, func(listed string) bool { return strings.EqualFold(listed, name) })
}
