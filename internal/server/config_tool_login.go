package server

import (
	"context"
	"errors"
	"fmt"
	"io/fs"

	"github.com/getfusi/mini/internal/auth"
	"github.com/getfusi/mini/internal/config"
)

func (s *Server) handleLogin(ctx context.Context, serverName string) (any, error) {
	flow, err := s.beginAuthFlow(ctx, authFlowParams{Server: serverName, FromAgent: true})
	if err != nil {
		return nil, s.explainFinishingLoginOnPort(serverName, err)
	}
	if s.logins.stageOf(flow) == loginFinishing {
		return map[string]any{
			"ok":   true,
			"note": "The browser is back from the login to " + flow.server + " and mini is finishing it. Check status shortly.",
		}, nil
	}
	sc, err := s.loadServerConfig(flow.server)
	if err != nil {
		return nil, err
	}
	return loginStartResponse(sc, flow.login.AuthURL()), nil
}

func (s *Server) explainFinishingLoginOnPort(name string, err error) error {
	var taken *auth.CallbackPortTakenError
	if !errors.As(err, &taken) {
		return err
	}
	other, stage := s.logins.onPort(taken.Port)
	if stage != loginFinishing {
		return err
	}
	return fmt.Errorf("the login to %s didn't start, because mini is finishing the login to %s; try again shortly",
		name, other)
}

func (s *Server) loadOAuthServerConfig(serverName string) (config.ServerConfig, error) {
	sc, err := s.loadServerConfig(serverName)
	if err != nil {
		return config.ServerConfig{}, fmt.Errorf("load server config: %w", err)
	}
	return sc, auth.ValidateOAuthServer(serverName, sc)
}

func loginStartResponse(sc config.ServerConfig, authURL string) map[string]any {
	note := "Open the URL in a browser to log in to " + sc.Name + ". mini reconnects to " + sc.Name +
		" on its own once the login finishes."
	if sc.AgentAdded {
		note = checkBeforeLoginNote(sc, authURL)
	}
	return map[string]any{"ok": true, "url": authURL, "note": note}
}

func (s *Server) loadServerConfig(serverName string) (config.ServerConfig, error) {
	sc, err := config.LoadServer(s.configDir, serverName)
	if errors.Is(err, fs.ErrNotExist) {
		return config.ServerConfig{}, fmt.Errorf("server %q not found in config", serverName)
	}
	return sc, err
}
