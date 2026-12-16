package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"

	"golang.org/x/oauth2"

	"github.com/getfusi/mini/internal/auth/provider"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/invoke"
	"github.com/getfusi/mini/internal/ops"
	"github.com/getfusi/mini/internal/transport"
)

type signInRemedyParams struct {
	configDir string
	server    config.ServerConfig
}

// signInRemedy says what fixes a 401: a login for a server that logs in through the browser, or the token
// in the server's file for one that sends its own credential, which `mini login` can't log in to.
func signInRemedy(p signInRemedyParams, err error) error {
	var unauthorized *transport.UnauthorizedError
	if !errors.As(err, &unauthorized) {
		return loginProblem(p.server.Name, err)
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

func newCommandProviders() *provider.Registry {
	providers := provider.NewRegistry()
	providers.ReportSaveFailures(func(serverName string, err error) {
		printNotice(
			os.Stderr,
			"mini: renewed the login for %s but couldn't save it: %v. The next command may ask you to log in again.\n",
			serverName,
			err,
		)
	})
	return providers
}

// loginProblem says in one line what went wrong with the login the auth provider couldn't use, and what
// to do, without the context the layers above added; Unwrap still reaches the provider's error. It returns
// any other error unchanged.
func loginProblem(serverName string, err error) error {
	switch {
	case errors.Is(err, provider.ErrTransientRefresh) && errors.Is(err, context.Canceled):
		// Ctrl-C closes the command's registry, which cancels the refresh: an interruption, not a login problem.
		return context.Canceled
	case errors.Is(err, provider.ErrTransientRefresh):
		msg := fmt.Sprintf("couldn't renew the login for %s, try again: %s", serverName, refreshFailureReason(err))
		return &invoke.PlainError{Msg: msg, Err: err}
	case errors.Is(err, transport.ErrReauthRequired):
		return &invoke.PlainError{Msg: singleLine(remedySentence(err)), Err: err}
	}
	return err
}

func isLoginProblem(err error) bool {
	return errors.Is(err, transport.ErrReauthRequired) || errors.Is(err, provider.ErrTransientRefresh)
}

// remedySentence is the innermost error that still names the remedy, which is the provider's own sentence.
func remedySentence(err error) error {
	for next := errors.Unwrap(err); errors.Is(next, transport.ErrReauthRequired); next = errors.Unwrap(err) {
		err = next
	}
	return err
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
