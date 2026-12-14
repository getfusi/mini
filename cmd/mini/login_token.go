package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"

	"golang.org/x/oauth2"

	"github.com/getfusi/mini/internal/auth"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/ops"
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
		printNotice(os.Stderr, "mini: token for %s is expired — run: mini auth %s\n", p.server.Name, p.server.Name)
		return nil, fmt.Errorf("expired")
	}
	return refreshAndSaveLogin(p)
}

func refreshAndSaveLogin(p loginRefreshParams) (*oauth2.Token, error) {
	refreshed, err := auth.Refresh(p.ctx, auth.RefreshParams{Server: *p.server, Login: p.login})
	if err != nil {
		printNotice(os.Stderr, "mini: refresh token for %s failed — run: mini auth %s\n", p.server.Name, p.server.Name)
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

func recordAuthorizationFailure(configDir string, sc config.ServerConfig, cause error) {
	challenge, ok := challengeFromError(cause)
	if ok {
		auth.RecordAuthorizationChallenge(configDir, sc, challenge)
	}
}

func challengeFromError(err error) (auth.Challenge, bool) {
	var unauthorized *transport.UnauthorizedError
	var status *transport.HTTPStatusError
	var challenge auth.Challenge
	switch {
	case errors.As(err, &unauthorized):
		challenge.StatusCode, challenge.WWWAuthenticate = http.StatusUnauthorized, unauthorized.WWWAuthenticate
	case errors.As(err, &status):
		challenge.StatusCode, challenge.WWWAuthenticate = status.StatusCode, status.WWWAuthenticate
	default:
		return challenge, false
	}
	return challenge, true
}

type signInRemedyParams struct {
	configDir string
	server    config.ServerConfig
}

// signInRemedy says what fixes a 401: a login for a server that signs in through the browser, or the token
// in the server's file for one that sends its own credential, which `mini auth` can't log in to.
func signInRemedy(p signInRemedyParams, err error) error {
	var unauthorized *transport.UnauthorizedError
	if !errors.As(err, &unauthorized) {
		return err
	}
	name := p.server.Name
	if sendsOwnCredential(p.server) {
		return fmt.Errorf(
			"%s turned mini away (401): check the token in %s",
			name,
			config.ServerPath(p.configDir, name),
		)
	}
	return fmt.Errorf("%s needs you to sign in: run `mini auth %s`", name, name)
}

func sendsOwnCredential(sc config.ServerConfig) bool {
	return !sc.UsesOAuthLogin() && !ops.MayNeedOAuth(sc)
}
