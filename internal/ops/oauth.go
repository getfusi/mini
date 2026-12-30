package ops

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"unicode"

	"github.com/getfusi/mini/internal/auth"
	"github.com/getfusi/mini/internal/catalog"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/transport"
)

type DetectOAuthParams struct {
	ConfigDir string
	Server    config.ServerConfig
	ConnErr   error
}

// DetectOAuth reports whether ConnErr proves Server needs OAuth, recording the finding
// so later loads of the server config merge OAuth auth in.
func DetectOAuth(ctx context.Context, p DetectOAuthParams) (bool, error) {
	sc := p.Server
	if !MayNeedOAuth(sc) {
		return false, nil
	}
	// Skip re-running the PRM probe and rewriting the marker on every
	// reconnect backoff cycle against a persistently-401 upstream.
	if config.IsOAuthDetected(p.ConfigDir, sc.Name) {
		return true, nil
	}
	var uerr *transport.UnauthorizedError
	if !errors.As(p.ConnErr, &uerr) || !auth.RequiresOAuth(ctx, sc, uerr.WWWAuthenticate) {
		return false, nil
	}
	if err := config.MarkOAuthDetected(p.ConfigDir, sc.Name); err != nil {
		return false, err
	}
	return true, nil
}

// MayNeedOAuth reports whether connecting to sc could prove it needs an OAuth login.
func MayNeedOAuth(sc config.ServerConfig) bool {
	// Before auth is configured any header may hold a credential under a custom name (e.g. X-Api-Key),
	// and an expired static key answers with the same 401 as OAuth.
	return !sc.AgentAdded && sc.Auth == nil && sc.IsHTTPTransport() && len(sc.Headers) == 0
}

const TokenDocsURL = "https://mini.getfusi.com/docs/logins/#tokens-and-api-keys"

// NeedsTokenError replaces a refused connection's error when no login can fix it. It matches
// transport.ErrReauthRequired because retrying doesn't help either, so check for it first.
type NeedsTokenError struct {
	Server, File string
	Cause        error
}

func (e *NeedsTokenError) Error() string        { return TokenStep(e.Server, e.File) }
func (e *NeedsTokenError) Unwrap() error        { return e.Cause }
func (e *NeedsTokenError) Is(target error) bool { return target == transport.ErrReauthRequired }

// AsNeedsTokenError returns nil when connErr isn't a refusal, or when a login could fix it.
func AsNeedsTokenError(configDir string, sc config.ServerConfig, connErr error) error {
	var refused *transport.UnauthorizedError
	if !errors.As(connErr, &refused) && !errors.Is(connErr, transport.ErrReauthRequired) || !NeedsToken(sc) {
		return nil
	}
	return &NeedsTokenError{Server: sc.Name, File: config.ServerPath(configDir, sc.Name), Cause: connErr}
}

// NeedsToken looks only at sc's settings, not at saved logins.
func NeedsToken(sc config.ServerConfig) bool {
	hasOwnApp := sc.Auth != nil && sc.Auth.ClientID != ""
	sendsCredential := !sc.UsesOAuthLogin() && (sc.Auth != nil || len(sc.Headers) > 0)
	if hasOwnApp || sendsCredential {
		return false
	}
	known, err := catalog.Load()
	return err == nil && slices.ContainsFunc(known.Entries, func(entry catalog.Entry) bool {
		return entry.Auth == catalog.AuthToken && catalog.Host(entry.URL) == catalog.Host(sc.URL)
	})
}

// CatalogLoginURL returns the catalog's own URL for the server at rawURL, when that server logs in through the browser.
// Use the returned URL, not rawURL, so that what mini trusts is what it connects to.
func CatalogLoginURL(rawURL string) (string, bool) {
	return findCatalogLogin(rawURL, func(listed, added *url.URL) bool { return *listed == *added })
}

// CatalogLoginURLOnHost is CatalogLoginURL for a rawURL whose path may differ from the catalog's.
func CatalogLoginURLOnHost(rawURL string) (string, bool) {
	return findCatalogLogin(rawURL, func(listed, added *url.URL) bool {
		return listed.Scheme == added.Scheme && listed.Host == added.Host
	})
}

// findCatalogLogin reads the catalog built into this binary, because the published one is unsigned.
func findCatalogLogin(rawURL string, matches func(listed, added *url.URL) bool) (string, bool) {
	added, ok := plainAddress(rawURL)
	if !ok {
		return "", false
	}
	known, err := catalog.Load()
	if err != nil {
		return "", false
	}
	for _, entry := range known.Entries {
		listed, ok := plainAddress(entry.URL)
		if ok && entry.Auth == catalog.AuthOAuth2 && matches(listed, added) {
			return entry.URL, true
		}
	}
	return "", false
}

func plainAddress(rawURL string) (*url.URL, bool) {
	u, err := url.Parse(rawURL)
	if err != nil || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return nil, false
	}
	// Lowercasing turns some other letters into ASCII ones, but mini would connect to the host with those letters.
	if strings.ContainsFunc(u.Host, func(r rune) bool { return r > unicode.MaxASCII }) {
		return nil, false
	}
	canonical, err := auth.CanonicalResourceURI(rawURL)
	if err != nil {
		return nil, false
	}
	u, err = url.Parse(canonical)
	return u, err == nil
}

func TokenStep(serverName, file string) string {
	return fmt.Sprintf("%s needs a token; add it to %s as %s shows", serverName, file, TokenDocsURL)
}

// TokenStepForAgent never invites the token into the chat, where it would stay in the conversation.
func TokenStepForAgent(serverName, file string) string {
	return fmt.Sprintf(
		"server %q needs a token, and logging in can't replace it. Ask the user to add one to %s as %s shows; "+
			"mini connects within seconds of the save. Never ask for the token in chat.",
		serverName, file, TokenDocsURL)
}
