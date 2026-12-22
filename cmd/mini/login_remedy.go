package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"

	"golang.org/x/oauth2"

	"github.com/getfusi/mini/internal/auth/provider"
	"github.com/getfusi/mini/internal/catalog"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/invoke"
	"github.com/getfusi/mini/internal/ops"
	"github.com/getfusi/mini/internal/transport"
)

type loginRemedyParams struct {
	configDir      string
	server         config.ServerConfig
	commandEndedBy error
}

// loginRemedy returns nil for an error that isn't about a login.
func loginRemedy(p loginRemedyParams, err error) error {
	name := p.server.Name
	var turnedAway *transport.UnauthorizedError
	var remedy *transport.AuthRemedyError
	switch {
	case refreshRanOutOfTime(err, p.commandEndedBy):
		return explained(err, "couldn't renew the login for %s in time, try again", name)
	case refreshInterrupted(err):
		return context.Canceled
	case errors.Is(err, provider.ErrTransientRefresh):
		return explained(err, "couldn't renew the login for %s, try again: %s", name, refreshFailureReason(err))
	case errors.As(err, &turnedAway):
		return turnedAwayRemedy(p, err)
	case errors.As(err, &remedy) && cannotLogInWithoutToken(p.server):
		return explained(err, "%s", tokenStep(name, config.ServerPath(p.configDir, name)))
	case errors.As(err, &remedy):
		return savedLoginRemedy(name, remedy)
	}
	return nil
}

func turnedAwayRemedy(p loginRemedyParams, err error) error {
	name := p.server.Name
	if sendsOwnCredential(p.server) {
		return explained(
			err,
			"%s turned mini away (401): check the token in %s",
			name,
			config.ServerPath(p.configDir, name),
		)
	}
	if cannotLogInWithoutToken(p.server) {
		return explained(err, "%s", tokenStep(name, config.ServerPath(p.configDir, name)))
	}
	return explained(err, "%s needs a login; run `mini login %s`", name, name)
}

func cannotLogInWithoutToken(sc config.ServerConfig) bool {
	if sc.Auth != nil && sc.Auth.ClientID != "" {
		return false
	}
	known, err := catalog.Load()
	return err == nil && slices.ContainsFunc(known.Entries, func(entry catalog.Entry) bool {
		return entry.Auth == catalog.AuthToken && catalog.Host(entry.URL) == catalog.Host(sc.URL)
	})
}

func tokenStep(serverName, file string) string {
	return fmt.Sprintf(
		"%s needs a token; add it to %s as https://mini.getfusi.com/docs/logins/ shows",
		serverName,
		file,
	)
}

func savedLoginRemedy(serverName string, remedy *transport.AuthRemedyError) error {
	var refusal *oauth2.RetrieveError
	if errors.As(remedy, &refusal) {
		return explained(
			remedy,
			"%s needs a new login (the provider refused to renew it); run `mini login %s`",
			serverName,
			serverName,
		)
	}
	return explained(remedy, "%s", singleLine(remedy))
}

func explained(cause error, format string, args ...any) error {
	return &invoke.PlainError{Msg: fmt.Sprintf(format, args...), Err: cause}
}

func sendsOwnCredential(sc config.ServerConfig) bool {
	return !sc.UsesOAuthLogin() && !ops.MayNeedOAuth(sc)
}

func refreshRanOutOfTime(err, commandEndedBy error) bool {
	return errors.Is(err, provider.ErrTransientRefresh) &&
		(errors.Is(err, context.DeadlineExceeded) || errors.Is(commandEndedBy, context.DeadlineExceeded))
}

func refreshInterrupted(err error) bool {
	return errors.Is(err, provider.ErrTransientRefresh) && errors.Is(err, context.Canceled)
}

func refreshFailureReason(err error) string {
	var refused *oauth2.RetrieveError
	if errors.As(err, &refused) && refused.Response != nil {
		return refused.Response.Status
	}
	var request *url.Error
	if errors.As(err, &request) {
		return singleLine(request.Err)
	}
	return singleLine(err)
}
