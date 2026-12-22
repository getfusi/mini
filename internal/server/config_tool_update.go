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

type toolTarget struct {
	toolChange
	requested string
	tool      string
	found     bool
}

func (s *Server) updateConfig(session *Session, p configureParams) (any, error) {
	r, err := parseUpdateRequest(p.raw)
	if err != nil {
		return nil, err
	}
	if r.server, err = s.configuredServer(p.Action, p.ServerName); err != nil {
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

func (s *Server) tryProjections(session *Session, r updateRequest) (any, error) {
	file, _ := config.ReadUnexpandedServer(s.configDir, r.server) //nolint:errcheck // Trials work while it's broken.
	file.Projections = s.projections.snapshot(r.server)
	names := s.toolNames(r.server, &file)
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
	return updateReply{OK: true, serverSettings: serverSettings{
		Server: r.server, SessionProjections: tried, Note: names.uncheckedNote(&file),
	}}, nil
}

type savedUpdate struct {
	request       updateRequest
	targets       []toolTarget
	note          string
	before, after *config.ServerConfig
}

func (s *Server) saveUpdate(session *Session, r updateRequest) (any, error) {
	unlock := s.serverLocks.lock(r.server)
	defer unlock()

	update := savedUpdate{request: r}
	var refusal, err error
	update.after, err = config.EditServerFile(
		s.configDir, r.server, func(file *config.ServerConfig) (change config.ServerFileChange, _ error) {
			update.before = file
			names := s.toolNames(r.server, file)
			update.targets, change, refusal = r.plan(names, file)
			update.note = names.uncheckedNote(file)
			return change, refusal
		})
	if refusal != nil {
		return nil, refusal
	}
	if err != nil {
		return nil, r.saveError(err)
	}
	s.reconcileLocked(r.server)
	update.endTrials(session)
	return s.toolNames(r.server, update.after).describeUpdate(update), nil
}

func (u savedUpdate) endTrials(session *Session) {
	for _, t := range u.targets {
		if t.setsProjection {
			session.SetProjection(toolFullName(u.request.server, t.tool), nil)
		}
	}
}

func (n toolNames) describeUpdate(u savedUpdate) updateReply {
	tools := make(map[string]toolSettings, len(u.targets))
	for _, t := range u.targets {
		tools[n.agentName(t.tool)] = n.toolSettings(t.tool, u.after)
	}
	var notes []string
	if u.after == u.before {
		notes = append(notes, "the file already had these settings")
	}
	if u.turnedOnATool() {
		notes = append(notes, "some apps load a chat's tools only when it starts; "+
			"if a tool turned on here isn't in your tool list, tell the user to start a new chat to use it")
	}
	if u.note != "" {
		notes = append(notes, u.note)
	}
	return updateReply{OK: true, serverSettings: serverSettings{
		Server: n.server, NewTools: u.request.newTools, Tools: tools, Note: strings.Join(notes, "; "),
	}}
}

func (u savedUpdate) turnedOnATool() bool {
	return slices.ContainsFunc(u.targets, func(t toolTarget) bool {
		return t.found && !u.before.Permissions.Enables(t.tool) && u.after.Permissions.Enables(t.tool)
	})
}

func (n toolNames) uncheckedNote(file *config.ServerConfig) string {
	if n.known {
		return ""
	}
	return n.whyUnknown(file) + "; the tool names weren't checked"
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
	if !names.known && r.newTools != "" && r.newTools != file.Permissions.ForNewTools() {
		return nil, none, notConnected(r.server, file)
	}
	for _, t := range targets {
		if err := t.check(names, file); err != nil {
			return nil, none, err
		}
	}
	change := r.fileChange(targets, names, file)
	if err := names.checkNewAliases(targets, file, change.Projections); err != nil {
		return nil, none, err
	}
	return targets, change, nil
}

func (r updateRequest) fileChange(
	targets []toolTarget, names toolNames, file *config.ServerConfig,
) config.ServerFileChange {
	permissions, projections := make(map[string]config.Permission), make(map[string]*config.ProjectionConfig)
	for _, t := range targets {
		if t.permission != "" {
			permissions[t.tool] = t.permission
		}
		if t.setsProjection {
			projections[t.tool] = t.rule(file.Projections[t.tool])
		}
	}
	change := config.ServerFileChange{Projections: projections}
	if r.changesPermissions() {
		updated := file.Permissions.Updated(config.PermissionsUpdate{
			NewTools: r.newTools, Tools: permissions, ServerTools: names.upstreamNames(),
		})
		change.Permissions = &updated
	}
	return change
}

func (r updateRequest) targets(names toolNames) ([]toolTarget, error) {
	targets := make([]toolTarget, 0, len(r.tools))
	requestedAs := make(map[string]string)
	for _, requested := range slices.Sorted(maps.Keys(r.tools)) {
		tool, found := names.resolve(requested)
		if tool != config.AnyTool && !config.ValidToolName.MatchString(tool) {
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
	if t.tool == config.AnyTool {
		return t.checkAnyTool(file)
	}
	if names.known {
		wrongCase := t.permission != "" && names.hasInAnotherCase(t.tool)
		// For a tool the server dropped, only what the file already holds can change.
		if t.found || (t.addsNothing(file) && !wrongCase) {
			return nil
		}
		return noSuchTool(names.server, t.requested)
	}
	keepsPermission := file.Permissions.Lists(t.tool) && file.Permissions.For(t.tool) == t.permission
	if t.permission != "" && !keepsPermission {
		return notConnected(names.server, file)
	}
	return nil
}

func (t toolTarget) checkAnyTool(file *config.ServerConfig) error {
	if t.permission != "" {
		return errors.New(`"*" takes only a projection; name each tool to change its permission`)
	}
	if t.newAlias(file) != "" {
		return errors.New(`"*" can't have an alias; give the alias to one tool`)
	}
	return nil
}

func (t toolTarget) addsNothing(file *config.ServerConfig) bool {
	if t.setsProjection && (t.projection != nil || file.Projections[t.tool] == nil) {
		return false
	}
	return (t.setsProjection || t.permission != "") && (t.permission == "" || file.Permissions.Lists(t.tool))
}

func (t toolTarget) newAlias(file *config.ServerConfig) string {
	saved := file.Projections[t.tool]
	rule := t.rule(saved)
	// A clash already in the file must not stop get_config's answer from being sent back.
	if rule == nil || rule.Alias == t.tool || (saved != nil && saved.Alias == rule.Alias) {
		return ""
	}
	return rule.Alias
}

func (n toolNames) checkNewAliases(
	targets []toolTarget, file *config.ServerConfig, changes map[string]*config.ProjectionConfig,
) error {
	rules := make(map[string]*config.ProjectionConfig)
	maps.Copy(rules, file.Projections)
	maps.Copy(rules, changes)
	maps.DeleteFunc(rules, func(_ string, rule *config.ProjectionConfig) bool { return rule == nil })
	tools := n.upstreamNames()
	if !n.known {
		tools = namesInFile(&config.ServerConfig{Permissions: file.Permissions, Projections: rules})
	}
	aliases := config.AliasesFromProjections(rules)
	resolved := registry.ResolveAliases(tools, aliases)
	for _, t := range targets {
		if alias := t.newAlias(file); alias != "" && resolved.WasDropped(t.tool) {
			delete(aliases, t.tool)
			return aliasTaken(t.requested, alias, toolNamed(alias, tools, aliases))
		}
	}
	return nil
}

func toolNamed(name string, tools []string, aliases map[string]string) string {
	for _, tool := range tools {
		if tool == name || aliases[tool] == name {
			return tool
		}
	}
	return ""
}

func aliasTaken(tool, alias, holder string) error {
	return fmt.Errorf(
		"%s can't have the alias %q because %s has that name, so nothing was changed; choose another alias",
		tool, alias, holder,
	)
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
