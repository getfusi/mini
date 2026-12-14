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
	flow, err := s.beginAuthFlow(ctx, authFlowParams{Server: serverName, RefuseDisabled: true})
	if err != nil {
		return nil, err
	}
	return loginStartResponse(flow.server, flow.login.AuthURL()), nil
}

func (s *Server) loadOAuthServerConfig(serverName string) (config.ServerConfig, error) {
	sc, err := s.loadServerConfig(serverName)
	if err != nil {
		return config.ServerConfig{}, fmt.Errorf("load server config: %w", err)
	}
	return sc, auth.ValidateOAuthServer(serverName, sc)
}

func loginStartResponse(serverName, authURL string) map[string]any {
	return map[string]any{
		"ok":   true,
		"url":  authURL,
		"note": "Open the URL in a browser to log in to " + serverName + ". mini reconnects to " + serverName + " on its own once the login finishes.",
	}
}

func (s *Server) loadServerConfig(serverName string) (config.ServerConfig, error) {
	sc, err := config.LoadServer(s.configDir, serverName)
	if errors.Is(err, fs.ErrNotExist) {
		return config.ServerConfig{}, fmt.Errorf("server %q not found in config", serverName)
	}
	return sc, err
}
