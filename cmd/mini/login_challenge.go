package main

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/getfusi/mini/internal/auth"
	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/ops"
	"github.com/getfusi/mini/internal/transport"
)

func recordAuthorizationFailure(configDir string, sc config.ServerConfig, cause error) {
	challenge, ok := challengeFromError(cause)
	if ok {
		challenge.SavedAt = clock.System().Now()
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

// signInRemedy says what fixes a 401: a login for a server that logs in through the browser, or the token
// in the server's file for one that sends its own credential, which `mini login` can't log in to.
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
	return fmt.Errorf("%s needs you to log in: run `mini login %s`", name, name)
}

func sendsOwnCredential(sc config.ServerConfig) bool {
	return !sc.UsesOAuthLogin() && !ops.MayNeedOAuth(sc)
}
