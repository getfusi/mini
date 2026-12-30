package server

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/ops"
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
	result := map[string]any{"ok": true, "server": sc.Name}
	var notes []string
	if u := s.upstreams.get(sc.Name); u != nil && u.needsLogin() {
		notes = append(notes, s.startLoginOfAdded(ctx, sc.Name, result))
	}
	if ignored := ignoredCredentials(req.config); len(ignored) > 0 {
		notes = append(notes, strings.Join(ignored, ", ")+
			" ignored: mini never takes credentials from an agent; the user can add them to the server's file")
	}
	if len(notes) > 0 {
		result["note"] = strings.Join(notes, " ")
	}
	return result, nil
}

// startLoginOfAdded runs under the lock the add took, so a remove_server can't come between the two.
func (s *Server) startLoginOfAdded(ctx context.Context, name string, result map[string]any) (note string) {
	result["needs_login"] = true
	flow, err := s.beginAuthFlowLocked(ctx, authFlowParams{Server: name, FromAgent: true})
	if err != nil {
		reason := transport.RedactedError(err)
		s.logger.Warn("login of the added server didn't start", "server", name, "err", reason)
		return fmt.Sprintf(
			"%s is saved, but its login didn't start: %s. To try again, call config with action login and server %s.",
			name, reason, name)
	}
	result["url"] = flow.login.AuthURL()
	return fmt.Sprintf(
		"Ask the user to finish the login in their browser, at url if it didn't open. %s's tools appear once they do. "+
			"Wait for that before starting another login, which can cancel this one.",
		name)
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
		return errAlreadyRunning(u.cfg.Name)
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
	reason := ""
	switch {
	case errors.As(err, &needsToken):
		reason = "needs a token, which mini never takes from an agent, so it wasn't added. " +
			"Never ask for the token in chat. Ask the user to run this, which says where the token goes"
	case errors.Is(err, transport.ErrReauthRequired):
		reason = "needs a login, so it wasn't added. mini starts a login from an agent " + onlyForCatalog
	case errors.As(err, &refused):
		reason = "turned mini away (401), so it wasn't added. " +
			"It may need a login, which mini starts from an agent " + onlyForCatalog
	default:
		return err
	}
	// Keep the URL last, because redaction takes any text touching it as part of it.
	return fmt.Errorf("add_server: %s %s: mini add %s --url %s", sc.Name, reason, sc.Name, urlForShell(sc.URL))
}

const onlyForCatalog = "only for servers in its catalog, by their exact URL. " +
	"Confirm the URL with the user, then run this in a terminal, or ask them to"

// urlForShell leaves out a URL that a shell would run or expand part of, since agents paste the command it goes in.
func urlForShell(rawURL string) string {
	shown := transport.DisplayURL(rawURL)
	if strings.ContainsAny(shown, "$&;|<>()*!'\"` \\") {
		return "URL"
	}
	return shown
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
	// Loaded again, because the refused connect recorded that the server uses OAuth.
	if saved, err = config.LoadServer(s.configDir, name); err != nil {
		return fmt.Errorf("add_server: %w", err)
	}
	return s.replaceNeedingLogin(s.newUpstreamServer(saved))
}

func canKeepForLogin(sc config.ServerConfig, connErr error) bool {
	var needsToken *ops.NeedsTokenError
	return !sc.AgentAdded && errors.Is(connErr, transport.ErrReauthRequired) && !errors.As(connErr, &needsToken)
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

func errAlreadyRunning(name string) error {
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
	if sc.IsHTTPTransport() && sc.Command == "" && s.isCatalogLogin(sc.URL) {
		sc.AgentAdded = false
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
	if err := sc.InferTransport(); err != nil {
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
