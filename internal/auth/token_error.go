package auth

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"golang.org/x/oauth2"

	"github.com/getfusi/mini/internal/transport"
)

// tokenEndpointError replaces oauth2's message, which prints the whole response body when a refusal has no error code.
type tokenEndpointError struct {
	refusal *oauth2.RetrieveError
}

func (e *tokenEndpointError) Error() string {
	message := "oauth2: cannot fetch token"
	if e.refusal.Response != nil {
		message += ": " + e.refusal.Response.Status
	}
	if e.refusal.ErrorCode != "" {
		message += ": " + strings.TrimPrefix(e.refusal.Error(), "oauth2: ")
	}
	return message
}

func (e *tokenEndpointError) Unwrap() error { return e.refusal }

// safeTokenError keeps what a refusal says without the values mini sent, which some providers repeat in it.
func safeTokenError(err error, sent ...string) error {
	if err == nil {
		return nil
	}
	var refusal *oauth2.RetrieveError
	if !errors.As(err, &refusal) {
		return safeTokenResponseFailure(err)
	}
	safe := &oauth2.RetrieveError{ErrorCode: refusal.ErrorCode}
	if refusal.Response != nil {
		code := refusal.Response.StatusCode
		status := strings.TrimSpace(fmt.Sprintf("%d %s", code, http.StatusText(code)))
		safe.Response = &http.Response{StatusCode: code, Status: status}
	}
	if refusal.ErrorCode != "" {
		redact := redactorOf(sent)
		safe.ErrorDescription = redact.Replace(refusal.ErrorDescription)
		safe.ErrorURI = redact.Replace(refusal.ErrorURI)
	}
	return &tokenEndpointError{refusal: safe}
}

func safeTokenResponseFailure(err error) error {
	// oauth2 flattens decoding errors into strings, which can quote a value from the response.
	switch msg := err.Error(); {
	case strings.HasPrefix(msg, "oauth2: cannot parse json:"),
		strings.HasPrefix(msg, "oauth2: cannot parse response:"):
		return errors.New("oauth2: cannot parse token response")
	case strings.HasPrefix(msg, "oauth2: cannot fetch token:"):
		return errors.New("oauth2: cannot read token response")
	}
	return transport.ScrubURLError(err)
}

func redactorOf(secrets []string) *strings.Replacer {
	var replacements []string
	for _, secret := range secrets {
		if secret == "" {
			continue
		}
		query := url.QueryEscape(secret)
		for _, form := range []string{secret, query, url.PathEscape(secret), strings.ReplaceAll(query, "+", "%20")} {
			replacements = append(replacements, form, "[redacted]")
		}
	}
	return strings.NewReplacer(replacements...)
}
