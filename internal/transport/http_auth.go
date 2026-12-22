package transport

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
)

// AuthorizationProvider supplies the auth header value, re-read on every request.
type AuthorizationProvider interface {
	Authorization(ctx context.Context) (string, error)
	// RefreshAuthorization refreshes only if the current value still equals stale.
	RefreshAuthorization(ctx context.Context, stale string) (string, error)
}

func (c *HTTPConnection) withAuthRetry(ctx context.Context, attempt func() (string, error)) error {
	sentAuth, err := attempt()
	if c.authProvider == nil || !isUnauthorized(err) {
		return err
	}
	if _, refreshErr := c.authProvider.RefreshAuthorization(ctx, sentAuth); refreshErr != nil {
		return refreshErr
	}
	_, err = attempt()
	if isUnauthorized(err) {
		return ReauthorizationError(c.serverName, err)
	}
	return err
}

func (c *HTTPConnection) postWithAuthRetry(ctx context.Context, call httpCall) (json.RawMessage, error) {
	var last postResult
	err := c.withAuthRetry(ctx, func() (string, error) {
		var err error
		last, err = c.post(ctx, call)
		return last.sentAuth, err
	})
	return last.body, err
}

func isUnauthorized(err error) bool {
	var uerr *UnauthorizedError
	return errors.As(err, &uerr)
}

// ErrReauthRequired marks failures that retrying can't fix: the user has to log in again or add a token.
var ErrReauthRequired = errors.New("login required")

// ReauthorizationError wraps cause with the remedy users should run.
func ReauthorizationError(serverName string, cause error) error {
	msg := fmt.Sprintf("%s needs a new login; run `mini login %s`: %v", serverName, serverName, cause)
	return &AuthRemedyError{msg: msg, cause: cause}
}

// NotLoggedInError reports that serverName has no stored token.
func NotLoggedInError(serverName string) error {
	return &AuthRemedyError{msg: fmt.Sprintf("%s is not logged in; run `mini login %s`", serverName, serverName)}
}

type AuthRemedyError struct {
	msg   string
	cause error
}

func (e *AuthRemedyError) Error() string        { return e.msg }
func (e *AuthRemedyError) Unwrap() error        { return e.cause }
func (e *AuthRemedyError) Is(target error) bool { return target == ErrReauthRequired }

func (c *HTTPConnection) applyAuthProvider(ctx context.Context, req *http.Request) (string, error) {
	if c.authProvider == nil {
		return "", nil
	}
	value, err := c.authProvider.Authorization(ctx)
	if err != nil {
		return "", err
	}
	req.Header.Set(c.authHeaderName, value)
	return value, nil
}

func (c *HTTPConnection) sendOneWithAuthRetry(
	ctx context.Context,
	client *http.Client,
	build func(context.Context) (*http.Request, string, error),
) (*http.Response, error) {
	var lastResp *http.Response
	err := c.withAuthRetry(ctx, func() (string, error) {
		req, sentAuth, err := build(ctx)
		if err != nil {
			return "", err
		}
		resp, err := client.Do(req)
		if err != nil {
			return sentAuth, ScrubURLError(err)
		}
		c.observeAuthorizationChallenge(resp)
		if resp.StatusCode == http.StatusUnauthorized {
			wwwAuth := wwwAuthenticate(resp.Header)
			//nolint:errcheck // the 401 and challenge determine auth handling; Close releases the response stream.
			resp.Body.Close()
			return sentAuth, &UnauthorizedError{WWWAuthenticate: wwwAuth}
		}
		lastResp = resp
		return sentAuth, nil
	})
	return lastResp, err
}
