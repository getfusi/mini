package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/getfusi/mini/internal/config"
)

type toolPermission string

const (
	permissionEnabled  toolPermission = "enabled"
	permissionDisabled toolPermission = "disabled"
)

var toolPermissions = []toolPermission{permissionEnabled, permissionDisabled}

func permissionOf(hidden bool) toolPermission {
	if hidden {
		return permissionDisabled
	}
	return permissionEnabled
}

func (p toolPermission) hides() bool { return p == permissionDisabled }

func (p toolPermission) newTools() config.NewTools {
	switch p {
	case permissionEnabled:
		return config.NewToolsVisible
	case permissionDisabled:
		return config.NewToolsHidden
	}
	return ""
}

type updateRequest struct {
	server string
	// newTools and each tool's permission are empty when the request leaves them out.
	newTools    toolPermission
	tools       map[string]toolChange
	sessionOnly bool
}

type toolChange struct {
	permission     toolPermission
	setsProjection bool
	// projection nil removes the rule, alias included.
	projection *config.ProjectionConfig
	setsAlias  bool
}

// rule keeps the saved alias when the request leaves it out, so changing what is trimmed doesn't rename the tool.
func (c toolChange) rule(saved *config.ProjectionConfig) *config.ProjectionConfig {
	if c.projection == nil || c.setsAlias || saved == nil {
		return c.projection
	}
	rule := *c.projection
	rule.Alias = saved.Alias
	return &rule
}

func parseUpdateRequest(raw json.RawMessage) (updateRequest, error) {
	// configureParams already holds server.
	fields, err := decodeFields(raw, "update_config", "action", "server", "tools", "new_tools", "session_only")
	if err != nil {
		return updateRequest{}, err
	}
	var r updateRequest
	if decodeField(fields, "session_only", &r.sessionOnly) != nil {
		return r, errors.New("session_only must be true or false")
	}
	if r.newTools, err = decodePermission(fields, "new_tools", "new_tools"); err != nil {
		return r, err
	}
	if r.tools, err = decodeToolChanges(fields["tools"]); err != nil {
		return r, err
	}
	if r.tools == nil && r.newTools == "" {
		return r, errors.New("update_config needs tools or new_tools: what to change")
	}
	return r, r.checkSessionOnly()
}

func (r updateRequest) checkSessionOnly() error {
	if !r.sessionOnly {
		return nil
	}
	if r.changesPermissions() {
		return errors.New("session_only tries projections only; leave it out to change permission or new_tools")
	}
	if _, ok := r.tools[config.AnyTool]; ok {
		return errors.New(`session_only can't try the "*" projection; try it on one tool`)
	}
	for _, name := range slices.Sorted(maps.Keys(r.tools)) {
		if rule := r.tools[name].projection; rule != nil && rule.Alias != "" {
			return fmt.Errorf("session_only can't try an alias; leave alias out of tools.%s.projection", name)
		}
	}
	return nil
}

func (r updateRequest) changesPermissions() bool {
	return r.newTools != "" ||
		slices.ContainsFunc(slices.Collect(maps.Values(r.tools)), func(c toolChange) bool { return c.permission != "" })
}

func decodeToolChanges(raw json.RawMessage) (map[string]toolChange, error) {
	if raw == nil {
		return nil, nil
	}
	var tools map[string]json.RawMessage
	if err := json.Unmarshal(raw, &tools); err != nil || tools == nil {
		return nil, errors.New(
			`tools must be an object of tool names, such as {"list_issues": {"permission": "disabled"}}`,
		)
	}
	changes := make(map[string]toolChange, len(tools))
	for _, name := range slices.Sorted(maps.Keys(tools)) {
		change, err := decodeToolChange(tools[name], "tools."+name)
		if err != nil {
			return nil, err
		}
		changes[name] = change
	}
	return changes, nil
}

func decodeToolChange(raw json.RawMessage, where string) (toolChange, error) {
	// read_only is accepted so that get_config's answer can be sent back.
	fields, err := decodeFields(raw, where, "permission", "projection", "read_only")
	if err != nil {
		return toolChange{}, err
	}
	var c toolChange
	if c.permission, err = decodePermission(fields, "permission", where+".permission"); err != nil {
		return c, err
	}
	var rule json.RawMessage
	if rule, c.setsProjection = fields["projection"]; !c.setsProjection {
		return c, nil
	}
	if c.projection, c.setsAlias, err = decodeProjection(rule); err != nil {
		return c, fmt.Errorf("%s.projection: %w", where, err)
	}
	return c, nil
}

func decodeProjection(raw json.RawMessage) (rule *config.ProjectionConfig, setsAlias bool, err error) {
	if err = json.Unmarshal(raw, &rule); err != nil {
		return nil, false, err
	}
	var options struct{ Alias *string }
	if err = json.Unmarshal(raw, &options); err != nil {
		return nil, false, err
	}
	if options.Alias != nil && *options.Alias != "" && !config.ValidToolName.MatchString(*options.Alias) {
		return nil, false, fmt.Errorf(
			"alias %q can't be a tool's name; use letters, digits, _, . and -",
			*options.Alias,
		)
	}
	return rule, options.Alias != nil, config.ValidateProjection(rule)
}

func decodePermission(fields map[string]json.RawMessage, key, where string) (toolPermission, error) {
	if _, sent := fields[key]; !sent {
		return "", nil
	}
	var p toolPermission
	if err := decodeField(fields, key, &p); err != nil || !slices.Contains(toolPermissions, p) {
		return "", fmt.Errorf(
			"%s must be %s, not %s",
			where,
			permissionChoices(),
			truncateRunes(string(fields[key]), 40),
		)
	}
	return p, nil
}

func permissionChoices() string {
	names := make([]string, len(toolPermissions))
	for i, p := range toolPermissions {
		names[i] = string(p)
	}
	return strings.Join(names, " or ")
}

func decodeFields(raw json.RawMessage, where string, known ...string) (map[string]json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return nil, fmt.Errorf("%s must be an object", where)
	}
	for _, name := range slices.Sorted(maps.Keys(fields)) {
		if !slices.Contains(known, name) {
			return nil, fmt.Errorf("%s has no field %q; it takes %s", where, name, strings.Join(known, ", "))
		}
	}
	return fields, nil
}

// decodeField leaves value alone when the field is absent, and refuses null, which json.Unmarshal would ignore.
func decodeField(fields map[string]json.RawMessage, name string, value any) error {
	raw, sent := fields[name]
	if !sent {
		return nil
	}
	if string(raw) == "null" {
		return errors.New(name + " is null")
	}
	return json.Unmarshal(raw, value)
}
