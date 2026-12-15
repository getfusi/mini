package main

import (
	"context"
	"fmt"
	"maps"
	"os"

	"golang.org/x/oauth2"

	"github.com/getfusi/mini/internal/auth"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/transport"
)

func injectOAuthTokens(ctx context.Context, configDir string, servers []config.ServerConfig) {
	for i := range servers {
		sc := &servers[i]
		if sc.Auth == nil || sc.Auth.Type != config.AuthTypeOAuth2 {
			continue
		}
		injectToken(ctx, configDir, sc)
	}
}

func injectToken(ctx context.Context, configDir string, sc *config.ServerConfig) {
	if sc.UnsetEnv != nil {
		return // dialing reports it; a refresh now would send a ${VAR} as the client secret
	}
	login, err := auth.LoadLoginFor(configDir, *sc)
	if auth.IsNotFound(err) {
		return
	}
	if err != nil {
		printNotice(os.Stderr, "mini: %v\n", transport.ReauthorizationError(sc.Name, err))
		return
	}
	token, err := ensureValidToken(loginRefreshParams{
		ctx: ctx, configDir: configDir, server: sc, login: login,
	})
	if err != nil {
		return
	}
	auth.ApplyBearerToken(sc, token.AccessToken)
}

type loginRefreshParams struct {
	ctx       context.Context
	configDir string
	server    *config.ServerConfig
	login     *auth.Login
}

func ensureValidToken(p loginRefreshParams) (*oauth2.Token, error) {
	if p.login.Token.Valid() {
		return p.login.Token, nil
	}
	if p.login.Token.RefreshToken == "" {
		printNotice(os.Stderr, "mini: the login for %s expired — run: mini login %s\n", p.server.Name, p.server.Name)
		return nil, fmt.Errorf("expired")
	}
	return refreshAndSaveLogin(p)
}

func refreshAndSaveLogin(p loginRefreshParams) (*oauth2.Token, error) {
	refreshed, err := auth.Refresh(p.ctx, auth.RefreshParams{Server: *p.server, Login: p.login})
	if err != nil {
		printNotice(
			os.Stderr,
			"mini: refreshing the login for %s failed — run: mini login %s\n",
			p.server.Name,
			p.server.Name,
		)
		return nil, err
	}
	p.login.Token = refreshed
	if saveErr := auth.SaveLogin(p.configDir, p.server.Name, p.login); saveErr != nil {
		printNotice(os.Stderr, "mini: save refreshed login for %s: %v\n", p.server.Name, saveErr)
	}
	return refreshed, nil
}

// withLoginToken leaves the caller's config as written, so a refused call is explained by how the server
// authenticates, not by the login token sent with it.
func withLoginToken(ctx context.Context, configDir string, sc config.ServerConfig) config.ServerConfig {
	if sc.Auth == nil || sc.Auth.Type != config.AuthTypeOAuth2 {
		return sc
	}
	sc.Headers = maps.Clone(sc.Headers)
	injectToken(ctx, configDir, &sc)
	return sc
}
