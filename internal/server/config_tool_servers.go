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
	unlock := s.serverNames.lock(sc.Name)
	defer unlock()
	if err := s.saveAndConnect(ctx, sc); err != nil {
		return nil, err
	}
	s.logger.Info("server added by the config tool", "server", sc.Name)
	result := map[string]any{"ok": true, "server": sc.Name}
	if ignored := ignoredCredentials(req.config); len(ignored) > 0 {
		result["note"] = strings.Join(ignored, ", ") +
			" ignored: mini never takes credentials from an agent; the user can add them to the server's file"
	}
	return result, nil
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
	err := s.changeSavedFiles(func() error {
		_, err := ops.AddServer(s.configDir, sc)
		return err
	})
	var existing *ops.ExistingServerError
	if errors.As(err, &existing) {
		return errAlreadyConfigured(existing.SavedName)
	}
	if err != nil {
		return fmt.Errorf("add_server: %w", err)
	}
	if err := s.connectSaved(ctx, sc.Name); err != nil {
		s.providerRegistry.Forget(sc.Name)
		return errors.Join(err, s.rollBackAdd(sc.Name))
	}
	return nil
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
	conn, toolList, err := s.openUpstream(ctx, saved)
	if err != nil {
		return err
	}
	return s.replaceConnected(s.newConfigServer(saved), connected{conn: conn, tools: toolList})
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
	return s.changeSavedFiles(func() error { return ops.RemoveServer(s.configDir, name) })
}

// changeSavedFiles keeps set_projection out; the caller holds the name's lock and has stopped what ran under it.
func (s *Server) changeSavedFiles(change func() error) error {
	s.persistMu.Lock()
	defer s.persistMu.Unlock()
	return change()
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
	unlock := s.serverNames.lock(name)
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
	if err := s.checkAgentTransport(sc); err != nil {
		return config.ServerConfig{}, err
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

func (s *Server) checkAgentTransport(sc config.ServerConfig) error {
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
