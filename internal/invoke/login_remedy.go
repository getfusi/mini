package invoke

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"golang.org/x/oauth2"

	"github.com/getfusi/mini/internal/auth"
	"github.com/getfusi/mini/internal/auth/provider"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/ops"
	"github.com/getfusi/mini/internal/termtext"
	"github.com/getfusi/mini/internal/transport"
)

type LoginRemedyParams struct {
	ConfigDir      string
	Server         config.ServerConfig
	CommandEndedBy error
}

// LoginRemedy returns nil for an error that isn't about a login.
func LoginRemedy(p LoginRemedyParams, err error) error {
	name := p.Server.Name
	var turnedAway *transport.UnauthorizedError
	var remedy *transport.AuthRemedyError
	needsToken := ops.AsNeedsTokenError(p.ConfigDir, p.Server, err)
	switch {
	case refreshRanOutOfTime(err, p.CommandEndedBy):
		return explained(err, "couldn't renew the login for %s in time, try again", name)
	case refreshInterrupted(err):
		return context.Canceled
	case errors.Is(err, provider.ErrTransientRefresh):
		return explained(err, "couldn't renew the login for %s, try again: %s", name, refreshFailureReason(err))
	case needsToken != nil:
		return needsToken
	case errors.As(err, &turnedAway):
		return turnedAwayRemedy(p, err)
	case errors.As(err, &remedy):
		return savedLoginRemedy(name, remedy)
	}
	return nil
}

func turnedAwayRemedy(p LoginRemedyParams, err error) error {
	name := p.Server.Name
	if SendsOwnCredential(p.Server) {
		return explained(
			err,
			"%s turned mini away (401): check the token in %s",
			name,
			config.ServerPath(p.ConfigDir, name),
		)
	}
	return explained(err, "%s needs a login; run `mini login %s`", name, name)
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
	return explained(remedy, "%s", SingleLine(remedy))
}

func explained(cause error, format string, args ...any) error {
	return &PlainError{Msg: fmt.Sprintf(format, args...), Err: cause}
}

func SendsOwnCredential(sc config.ServerConfig) bool {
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
	var refused *auth.TokenRefusal
	if errors.As(err, &refused) {
		return refused.Reason()
	}
	var request *url.Error
	if errors.As(err, &request) {
		return SingleLine(request.Err)
	}
	return SingleLine(err)
}

func SingleLine(err error) string {
	return termtext.Line(strings.Join(strings.Fields(transport.RedactedError(err).Error()), " "))
}
