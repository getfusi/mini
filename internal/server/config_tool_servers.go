package server

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"github.com/getfusi/mini/internal/auth"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/ops"
	"github.com/getfusi/mini/internal/shellquote"
	"github.com/getfusi/mini/internal/transport"
)

type agentServerRequest struct {
	name   string
	config *config.ServerConfig
}

func (s *Server) addServerFromAgent(ctx context.Context, req agentServerRequest) (any, error) {
	sc, err := s.agentServerConfig(req)
	if err != nil {
		return nil, fmt.Errorf("add_server: %w", err)
	}
	unlock := s.serverLocks.lock(sc.Name)
	defer unlock()
	if err := s.saveAndConnect(ctx, sc); err != nil {
		return nil, err
	}
	s.logger.Info("server added by the config tool", "server", sc.Name)
	return s.addedServerResponseLocked(ctx, sc.Name, ignoredCredentials(req.config)), nil
}

func (s *Server) addedServerResponseLocked(ctx context.Context, name string, ignored []string) map[string]any {
	result := map[string]any{"ok": true, "server": name}
	var notes []string
	if u := s.upstreams.get(name); u != nil && u.needsLogin() {
		authURL, note := s.startAddedLoginLocked(ctx, name)
		result["needs_login"] = true
		if authURL != "" {
			result["url"] = authURL
		}
		notes = append(notes, note)
	}
	if len(ignored) > 0 {
		notes = append(notes, strings.Join(ignored, ", ")+
			" ignored: mini never takes credentials from an agent; the user can add them to the server's file")
	}
	if len(notes) > 0 {
		result["note"] = strings.Join(notes, " ")
	}
	return result
}

func (s *Server) startAddedLoginLocked(ctx context.Context, name string) (authURL, note string) {
	flow, err := s.beginAuthFlowLocked(ctx, authFlowParams{Server: name, FromAgent: true, KeepOtherLogins: true})
	if err != nil {
		reason := transport.RedactedError(err)
		s.logger.Warn("login of the added server didn't start", "server", name, "err", reason)
		return "", s.explainLoginNotStarted(name, reason)
	}
	return flow.login.AuthURL(), fmt.Sprintf(
		"Ask the user to finish the login in their browser, at url if it didn't open. %s's tools appear once they do. "+
			"Wait for that before starting another login, which can cancel this one.",
		name)
}

func (s *Server) explainLoginNotStarted(name string, reason error) string {
	var taken *auth.CallbackPortTakenError
	if !errors.As(reason, &taken) {
		return fmt.Sprintf(
			"%s is saved, but its login didn't start: %s. To try again, call config with action login and server %s.",
			name, reason, name)
	}
	holder := fmt.Sprintf("another login or app is using port %d, where logins return", taken.Port)
	switch other, stage := s.logins.onPort(taken.Port); stage {
	case loginInBrowser:
		holder = fmt.Sprintf("the login to %s is still open and only one can be at a time", other)
	case loginFinishing:
		holder = fmt.Sprintf("mini is finishing the login to %s", other)
	case loginNone:
	}
	return fmt.Sprintf(
		"%s is saved, but its login hasn't started, because %s. "+
			"Once that is done, call config with action login and server %s.",
		name, holder, name)
}

func ignoredCredentials(raw *config.ServerConfig) []string {
	var fields []string
	if len(raw.Headers) > 0 {
		fields = append(fields, "headers")
	}
	if len(raw.Env) > 0 {
		fields = append(fields, "env")
	}
	if raw.Auth != nil {
		fields = append(fields, "auth")
	}
	return fields
}

func (s *Server) saveAndConnect(ctx context.Context, sc config.ServerConfig) error {
	if u := s.upstreams.get(sc.Name); u != nil {
		return s.errAlreadyAdded(u)
	}
	if err := s.refuseConfiguredName(sc.Name); err != nil {
		return err
	}
	// A token refresh or login for the name's earlier server may still run and save a token the new server picks up.
	s.remove(sc.Name, retireRemoved)
	_, err := ops.AddServer(s.configDir, sc)
	var existing *ops.ExistingServerError
	if errors.As(err, &existing) {
		return errAlreadyConfigured(existing.SavedName)
	}
	if err != nil {
		return fmt.Errorf("add_server: %w", err)
	}
	if err := s.connectSaved(ctx, sc.Name); err != nil {
		s.providerRegistry.Forget(sc.Name)
		return errors.Join(explainFailedAdd(sc, err), s.rollBackAdd(sc.Name))
	}
	return nil
}

func explainFailedAdd(sc config.ServerConfig, err error) error {
	var needsToken *ops.NeedsTokenError
	var refused *transport.UnauthorizedError
	switch {
	case errors.As(err, &needsToken):
		return fmt.Errorf(
			"add_server: %s needs a token, which mini never takes from an agent, so it wasn't added. "+
				"Never ask for the token in chat. Ask the user to run this, which says where the token goes: %s",
			sc.Name, addCommand(sc))
	case errors.Is(err, transport.ErrReauthRequired):
		return explainNoLogin(sc, "needs a login", "mini starts a login from an agent")
	case errors.As(err, &refused):
		return explainNoLogin(sc, "turned mini away (401)", "It may need a login, which mini starts from an agent")
	}
	return err
}

func explainNoLogin(sc config.ServerConfig, problem, whoStartsLogins string) error {
	if _, exact := ops.CatalogLoginURL(sc.URL); exact {
		return fmt.Errorf(
			"add_server: %s %s, so it wasn't added. It's in mini's catalog, but mini couldn't tell how to log in to it. "+
				"Try again later",
			sc.Name,
			problem,
		)
	}
	if listed, ok := ops.CatalogLoginURLOnHost(sc.URL); ok {
		return fmt.Errorf(
			"add_server: %s %s, so it wasn't added. mini can start its login only at the URL its catalog has for "+
				"this host. If that's the server the user wants, call add_server again with %s",
			sc.Name, problem, listed)
	}
	return fmt.Errorf(
		"add_server: %s %s, so it wasn't added. %s only for servers in its catalog, by their exact URL. "+
			"Confirm the URL with the user, then run this in a terminal, or ask them to: %s",
		sc.Name, problem, whoStartsLogins, addCommand(sc))
}

func addCommand(sc config.ServerConfig) string {
	command := "mini add " + sc.Name + " --url "
	if shown := transport.DisplayURL(sc.URL); shown == sc.URL {
		return command + shellquote.Word(shown)
	}
	return command + "URL. Replace URL with the user's whole URL, quoted for the shell; mini left part of it out here."
}

func (s *Server) refuseConfiguredName(name string) error {
	existing, err := config.FindServerFile(s.configDir, name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("add_server: %w", err)
	}
	return errAlreadyConfigured(existing.SavedName)
}

func (s *Server) connectSaved(ctx context.Context, name string) error {
	saved, err := config.LoadServer(s.configDir, name)
	if err != nil {
		return fmt.Errorf("add_server: %w", err)
	}
	err = s.openAndReplace(ctx, s.newUpstreamServer(saved))
	if !canKeepForLogin(saved, err) {
		return err
	}
	return s.replaceNeedingLogin(s.newUpstreamServer(saved))
}

func canKeepForLogin(sc config.ServerConfig, connErr error) bool {
	failure, _ := terminalStartupFailure(connErr)
	_, needsLogin := failure.(needsLoginStatus)
	return needsLogin && !sc.AgentAdded
}

func (s *Server) rollBackAdd(name string) error {
	if err := s.removeSavedFiles(name); err != nil {
		return fmt.Errorf(
			"add_server: %s is still saved, so mini will keep trying to connect it; remove it with remove_server: %w",
			name,
			err,
		)
	}
	return nil
}

func (s *Server) removeSavedFiles(name string) error {
	return ops.RemoveServer(s.configDir, name)
}

func (s *Server) errAlreadyAdded(u *upstreamServer) error {
	name := u.cfg.Name
	if u.needsLogin() {
		reason := s.startupStateWithLogin(u, s.clock.Now()).reason(name)
		return fmt.Errorf("add_server: %s is already saved, with the URL %s; %s",
			name, transport.DisplayURL(u.cfg.URL), reason)
	}
	return fmt.Errorf("add_server: %s is already running; remove it with remove_server first", name)
}

func errAlreadyConfigured(name string) error {
	return fmt.Errorf("add_server: a server named %s already exists; remove it with remove_server first", name)
}

func (s *Server) removeServerFromAgent(name string) (any, error) {
	if err := validateServerName(name); err != nil {
		return nil, fmt.Errorf("remove_server: %w", err)
	}
	name = s.savedServerName(name)
	unlock := s.serverLocks.lock(name)
	defer unlock()
	// Stopped before the files go, so nothing it ran can write them back.
	s.remove(name, retireRemoved)
	if err := s.removeSavedFiles(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf(
			"remove_server: %s is still saved, so mini will connect it again; try remove_server again: %w",
			name,
			err,
		)
	}
	s.logger.Info("server removed by the config tool", "server", name)
	return map[string]any{"ok": true, "server": name}, nil
}

func (s *Server) agentServerConfig(req agentServerRequest) (config.ServerConfig, error) {
	raw := req.config
	if raw == nil {
		return config.ServerConfig{}, errors.New("config is required")
	}
	name, err := agentServerName(req.name, raw.Name)
	if err != nil {
		return config.ServerConfig{}, err
	}
	// add_server's config runs on every start, so only the connection comes from the agent: it can't loosen
	// credentials, permissions, projections or timeouts, including fields added later.
	sc := config.ServerConfig{
		Name:       strings.ToLower(name),
		Transport:  raw.Transport,
		URL:        raw.URL,
		Command:    raw.Command,
		Args:       raw.Args,
		AgentAdded: true,
	}
	if err := s.resolveAgentTransport(&sc); err != nil {
		return config.ServerConfig{}, err
	}
	// A catalog address is mini's choice, not the agent's, so its own metadata may say where the login goes.
	if listed, ok := s.catalogLogin(sc.URL); ok && sc.IsHTTPTransport() {
		sc.URL, sc.AgentAdded = listed, false
	}
	return sc, nil
}

func agentServerName(server, configName string) (string, error) {
	if server != "" && configName != "" && server != configName {
		return "", fmt.Errorf("server %q and config.name %q differ; give the name once, as server", server, configName)
	}
	name := cmp.Or(server, configName)
	return name, validateServerName(name)
}

func (s *Server) resolveAgentTransport(sc *config.ServerConfig) error {
	if err := cmp.Or(sc.RefuseURLAndCommand(), sc.InferTransport()); err != nil {
		return fmt.Errorf("config %w", err)
	}
	if !sc.IsHTTPTransport() {
		if !s.cfg.DangerousAllowRuntimeStdio {
			return errors.New(
				"only http/sse/streamable transports are allowed; set dangerous_allow_runtime_stdio: true to enable stdio",
			)
		}
		return nil
	}
	if s.cfg.DangerousAllowPrivateURLs {
		return nil
	}
	return transport.ValidateURL(sc.URL)
}
