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
	// found is whether toolNames has the tool: see toolNames.known.
	found bool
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

type updateReply struct {
	OK bool `json:"ok"`
	serverSettings
}

// tryProjections uses the running rules, not the file, so a trial works while the file is broken.
func (s *Server) tryProjections(session *Session, r updateRequest) (any, error) {
	names := s.toolNames(r.server, &config.ServerConfig{Projections: s.projections.snapshot(r.server)})
	targets, err := r.targets(names)
	if err != nil {
		return nil, err
	}
	if i := slices.IndexFunc(targets, func(t toolTarget) bool { return !t.found }); i >= 0 && names.known {
		return nil, noSuchTool(r.server, targets[i].requested)
	}
	tried := make(map[string]*config.ProjectionConfig)
	for _, t := range targets {
		if t.setsProjection {
			session.SetProjection(toolFullName(r.server, t.tool), t.projection)
			tried[names.agentName(t.tool)] = t.projection
		}
	}
	return updateReply{OK: true, serverSettings: serverSettings{Server: r.server, SessionProjections: tried}}, nil
}

func (s *Server) saveUpdate(session *Session, r updateRequest) (any, error) {
	unlock := s.serverLocks.lock(r.server)
	defer unlock()

	var before *config.ServerConfig
	var targets []toolTarget
	var refusal error
	saved, err := config.EditServerFile(
		s.configDir, r.server, func(file *config.ServerConfig) (change config.ServerFileChange, _ error) {
			before = file
			targets, change, refusal = r.plan(s.toolNames(r.server, file), file)
			return change, refusal
		})
	if refusal != nil {
		return nil, refusal
	}
	if err != nil {
		return nil, r.saveError(err)
	}
	s.reconcileLocked(r.server)
	for _, t := range targets {
		if t.setsProjection {
			session.SetProjection(toolFullName(r.server, t.tool), nil)
		}
	}
	reply := s.toolNames(r.server, saved).updateReply(r, targets, saved)
	if saved == before {
		reply.Note = "the file already had these settings"
	}
	return reply, nil
}

// updateReply shows the settings the request's tools have now, whether or not it changed them.
func (n toolNames) updateReply(r updateRequest, targets []toolTarget, saved *config.ServerConfig) updateReply {
	tools := make(map[string]toolSettings, len(targets))
	for _, t := range targets {
		tools[n.agentName(t.tool)] = n.toolSettings(t.tool, saved)
	}
	return updateReply{OK: true, serverSettings: serverSettings{Server: n.server, NewTools: r.newTools, Tools: tools}}
}

func (r updateRequest) saveError(err error) error {
	err = fmt.Errorf("nothing was saved: %w", err)
	if r.changesPermissions() {
		return err
	}
	return fmt.Errorf("%w; session_only: true still applies projections to this session", err)
}

func (r updateRequest) plan(
	names toolNames, file *config.ServerConfig,
) ([]toolTarget, config.ServerFileChange, error) {
	var none config.ServerFileChange
	targets, err := r.targets(names)
	if err != nil {
		return nil, none, err
	}
	mode := r.newTools.newTools()
	if !names.known && mode != "" && mode != file.Permissions.NewToolsMode() {
		return nil, none, notConnected(r.server, file)
	}
	for _, t := range targets {
		if err := t.check(names, file); err != nil {
			return nil, none, err
		}
	}
	return targets, r.change(targets, names, file), nil
}

func (r updateRequest) change(
	targets []toolTarget, names toolNames, file *config.ServerConfig,
) config.ServerFileChange {
	hidden, projections := make(map[string]bool), make(map[string]*config.ProjectionConfig)
	for _, t := range targets {
		if t.permission != "" {
			hidden[t.tool] = t.permission.hides()
		}
		if t.setsProjection {
			projections[t.tool] = t.rule(file.Projections[t.tool])
		}
	}
	change := config.ServerFileChange{Projections: projections}
	if r.changesPermissions() {
		permissions := file.Permissions.Updated(config.PermissionsUpdate{
			NewTools: r.newTools.newTools(), Hidden: hidden, ServerTools: names.upstreamNames(),
		})
		change.Permissions = &permissions
	}
	return change
}

func (r updateRequest) targets(names toolNames) ([]toolTarget, error) {
	targets := make([]toolTarget, 0, len(r.tools))
	requestedAs := make(map[string]string)
	for _, requested := range slices.Sorted(maps.Keys(r.tools)) {
		tool, found := names.resolve(requested)
		if tool != anyTool && !config.ValidToolName.MatchString(tool) {
			return nil, noSuchTool(r.server, requested)
		}
		if earlier, twice := requestedAs[tool]; twice {
			return nil, fmt.Errorf("%s and %s are the same tool; send it once", earlier, requested)
		}
		requestedAs[tool] = requested
		targets = append(targets, toolTarget{
			toolChange: r.tools[requested], requested: requested, tool: tool, found: found,
		})
	}
	return targets, nil
}

func (t toolTarget) check(names toolNames, file *config.ServerConfig) error {
	switch {
	case t.tool == anyTool && t.permission != "":
		return errors.New(`"*" takes only a projection; name each tool to change its permission`)
	case t.tool == anyTool, names.known && t.found:
		return nil
	case names.known && !t.onlyRemoves(file):
		return noSuchTool(names.server, t.requested)
	case names.known, t.permission == "":
		return nil
	case !file.Permissions.Lists(t.tool), file.Permissions.Hides(t.tool) != t.permission.hides():
		return notConnected(names.server, file)
	}
	return nil
}

// onlyRemoves lets a request name what the file still holds for a tool the server no longer lists, to clear it.
func (t toolTarget) onlyRemoves(file *config.ServerConfig) bool {
	if t.setsProjection && (t.projection != nil || file.Projections[t.tool] == nil) {
		return false
	}
	return (t.setsProjection || t.permission != "") && (t.permission == "" || file.Permissions.Lists(t.tool))
}

func noSuchTool(server, tool string) error {
	return fmt.Errorf("%s has no tool %q, so nothing was changed; get_config lists its tools", server, tool)
}

func notConnected(server string, file *config.ServerConfig) error {
	if !file.IsEnabled() {
		return fmt.Errorf(
			"%s is turned off (enabled: false in its file), so its tools can't be checked and nothing was changed",
			server,
		)
	}
	return fmt.Errorf(
		"%s isn't connected, so its tools can't be checked and nothing was changed; try again once it connects "+
			"(status says why it isn't)", server,
	)
}
