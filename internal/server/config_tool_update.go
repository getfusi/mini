package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/getfusi/mini/internal/config"
)

type toolTarget struct {
	toolChange
	requested string
	tool      string
	listed    bool
}

func (s *Server) updateConfig(session *Session, raw json.RawMessage) (any, error) {
	r, err := parseUpdateRequest(raw)
	if err != nil {
		return nil, err
	}
	if r.server, err = s.configuredServer("update_config", r.server); err != nil {
		return nil, err
	}
	if r.sessionOnly {
		return s.tryProjections(session, r)
	}
	return s.saveUpdate(session, r)
}

// tryProjections uses the running rules, not the file, so a trial works while the file is broken.
func (s *Server) tryProjections(session *Session, r updateRequest) (any, error) {
	running := &config.ServerConfig{Projections: s.projections.snapshot(r.server)}
	names := s.toolNames(r.server, running)
	targets, err := r.targets(names, running)
	if err != nil {
		return nil, err
	}
	if i := slices.IndexFunc(targets, func(t toolTarget) bool { return !t.listed }); i >= 0 && names.known {
		return nil, noSuchTool(r.server, targets[i].requested)
	}
	_, projections := changesByTool(targets)
	tried := make(map[string]*config.ProjectionConfig, len(projections))
	for tool, rule := range projections {
		session.SetProjection(toolFullName(r.server, tool), rule)
		tried[names.agentName(tool)] = rule
	}
	return map[string]any{"ok": true, "server": r.server, "session_projections": tried}, nil
}

func (s *Server) saveUpdate(session *Session, r updateRequest) (any, error) {
	unlock := s.serverLocks.lock(r.server)
	defer unlock()

	var plan updatePlan
	var refusal error
	after, err := config.EditServerFile(
		s.configDir, r.server, func(file *config.ServerConfig) (config.ServerFileChange, error) {
			plan, refusal = r.plan(s.toolNames(r.server, file), file)
			return plan.change, refusal
		})
	if refusal != nil {
		return nil, refusal
	}
	if err != nil {
		return nil, r.saveError(err)
	}
	s.reconcileLocked(r.server)
	for tool := range plan.change.Projections {
		session.SetProjection(toolFullName(r.server, tool), nil)
	}
	return updateReply{before: plan.before, after: after, names: s.toolNames(r.server, after)}.build(plan.targets), nil
}

func (r updateRequest) saveError(err error) error {
	err = fmt.Errorf("nothing was saved: %w", config.SafeLoadError(err))
	if r.changesPermissions() {
		return err
	}
	return fmt.Errorf("%w; session_only: true still applies projections to this session", err)
}

type updatePlan struct {
	before  *config.ServerConfig
	targets []toolTarget
	change  config.ServerFileChange
}

func (r updateRequest) plan(names toolNames, file *config.ServerConfig) (updatePlan, error) {
	targets, err := r.targets(names, file)
	if err != nil {
		return updatePlan{}, err
	}
	mode := r.newTools.newTools()
	if !names.known && mode != "" && mode != file.Permissions.NewToolsMode() {
		return updatePlan{}, notConnected(r.server)
	}
	for _, t := range targets {
		if err := t.check(names, file); err != nil {
			return updatePlan{}, err
		}
	}
	hidden, projections := changesByTool(targets)
	plan := updatePlan{before: file, targets: targets, change: config.ServerFileChange{Projections: projections}}
	if r.changesPermissions() {
		permissions := file.Permissions.Updated(config.PermissionsUpdate{
			NewTools: mode, Hidden: hidden, ServerTools: names.listed,
		})
		plan.change.Permissions = &permissions
	}
	return plan, nil
}

func changesByTool(targets []toolTarget) (hidden map[string]bool, projections map[string]*config.ProjectionConfig) {
	hidden, projections = make(map[string]bool), make(map[string]*config.ProjectionConfig)
	for _, t := range targets {
		if t.permission != "" {
			hidden[t.tool] = t.permission.hides()
		}
		if t.setsProjection {
			projections[t.tool] = t.projection
		}
	}
	return hidden, projections
}

func (r updateRequest) targets(names toolNames, file *config.ServerConfig) ([]toolTarget, error) {
	targets := make([]toolTarget, 0, len(r.tools))
	requestedAs := make(map[string]string)
	for _, requested := range slices.Sorted(maps.Keys(r.tools)) {
		tool, listed := names.resolve(requested, file)
		if tool != anyTool && !config.ValidToolName.MatchString(tool) {
			return nil, noSuchTool(r.server, requested)
		}
		if earlier, twice := requestedAs[tool]; twice {
			return nil, fmt.Errorf("%s and %s are the same tool; send it once", earlier, requested)
		}
		requestedAs[tool] = requested
		targets = append(targets, toolTarget{
			toolChange: r.tools[requested], requested: requested, tool: tool, listed: listed,
		})
	}
	return targets, nil
}

func (t toolTarget) check(names toolNames, file *config.ServerConfig) error {
	switch {
	case t.tool == anyTool:
		if t.permission != "" {
			return errors.New(`"*" takes only a projection; name each tool to change its permission`)
		}
		return nil
	case t.listed:
		return nil
	case names.known:
		return t.checkOnlyRemoves(names.server, file)
	}
	unchanged := file.Permissions.Lists(t.tool) && file.Permissions.Hides(t.tool) == t.permission.hides()
	if t.permission != "" && !unchanged {
		return notConnected(names.server)
	}
	return nil
}

// checkOnlyRemoves lets a request drop, or send back unchanged, what the file still holds for a tool the server no
// longer lists.
func (t toolTarget) checkOnlyRemoves(server string, file *config.ServerConfig) error {
	rule, hasRule := file.Projections[t.tool]
	hasPermission := file.Permissions.Lists(t.tool)
	keepsOrRemovesRule := hasRule && (t.projection == nil || t.projection.Equal(rule))
	switch {
	case !hasRule && !hasPermission,
		t.setsProjection && !keepsOrRemovesRule,
		t.permission != "" && !hasPermission:
		return noSuchTool(server, t.requested)
	}
	return nil
}

func noSuchTool(server, tool string) error {
	return fmt.Errorf("%s has no tool %q, so nothing was changed; get_config lists its tools", server, tool)
}

func notConnected(server string) error {
	return fmt.Errorf(
		"%s isn't connected, so its tools can't be checked and nothing was changed; try again once it connects "+
			"(status says why it isn't)", server,
	)
}

type updateReply struct {
	before, after *config.ServerConfig
	names         toolNames
}

func (u updateReply) build(targets []toolTarget) map[string]any {
	reply := map[string]any{"ok": true, "server": u.names.server}
	if mode := u.after.Permissions.NewToolsMode(); mode != u.before.Permissions.NewToolsMode() {
		reply["new_tools"] = permissionOf(mode == config.NewToolsHidden)
	}
	tools := make(map[string]any)
	for _, t := range targets {
		if changed := u.changedSettings(t.tool); len(changed) > 0 {
			tools[u.names.agentName(t.tool)] = changed
		}
	}
	if len(tools) > 0 {
		reply["tools"] = tools
	}
	if len(reply) == 2 {
		reply["note"] = "the file already had these settings"
	}
	return reply
}

func (u updateReply) changedSettings(tool string) map[string]any {
	changed := make(map[string]any)
	if hidden := u.after.Permissions.Hides(tool); hidden != u.before.Permissions.Hides(tool) {
		changed["permission"] = permissionOf(hidden)
	}
	if rule := u.after.Projections[tool]; !rule.Equal(u.before.Projections[tool]) {
		changed["projection"] = rule
	}
	return changed
}
