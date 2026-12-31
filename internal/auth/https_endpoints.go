package auth

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"strings"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/transport"
)

// requireHTTPS refuses a cleartext authorization server URL, since the code, PKCE verifier, client
// secret and tokens cross it. Loopback never leaves the machine, and a private host is trusted only
// once mini has reached the user-configured private source, as the HTTP policy does.
// https://github.com/modelcontextprotocol/modelcontextprotocol/blob/8e12bf3c/docs/specification/2026-07-28/basic/authorization/security-considerations.mdx?plain=1#L36-L42
// https://www.rfc-editor.org/rfc/rfc8414.html#section-2
func (f *oauthHTTPFlow) requireHTTPS(ctx context.Context, endpoint, name string) error {
	u, err := parseHTTPURL(endpoint)
	if err != nil {
		return fmt.Errorf("oauth %s: %w", name, err)
	}
	host := transport.DialedHost(u)
	if u.Scheme == "https" || isLoopbackHost(host) || f.trustsPrivateHTTP(ctx, host) {
		return nil
	}
	return fmt.Errorf("oauth %s %s must use https", name, transport.DisplayURL(endpoint))
}

type CleartextServerError struct{ server string }

func (e *CleartextServerError) Error() string {
	return e.server + " needs a login, which mini won't send over unencrypted http; use its https:// address"
}

func refuseCleartextServer(sc config.ServerConfig) error {
	if !sc.AgentAdded {
		return nil
	}
	u, err := url.Parse(sc.URL)
	if err != nil {
		return transport.ScrubURLError(err)
	}
	if u.Scheme != "http" || isLoopbackHost(transport.DialedHost(u)) {
		return nil
	}
	return &CleartextServerError{server: sc.Name}
}

// refuseUnnamedSignInSite is needed because the user is asked whether the site looks right.
func refuseUnnamedSignInSite(sc config.ServerConfig) error {
	if !sc.AgentAdded || SignInSite(sc.Auth.AuthURL) != "" {
		return nil
	}
	return fmt.Errorf("%s's login page has an address mini can't name for certain, so mini won't open it", sc.Name)
}

func isLoopbackHost(host string) bool {
	if strings.TrimSuffix(host, ".") == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (f *oauthHTTPFlow) trustsPrivateHTTP(ctx context.Context, host string) bool {
	if !f.privateReady() {
		return false
	}
	return host == transport.DialedHost(f.origin) || len(privateAuthAddresses(ctx, host)) > 0
}

func (f *oauthHTTPFlow) requireHTTPSEndpoints(ctx context.Context, a *config.AuthConfig) error {
	endpoints := [][2]string{{"authorization_endpoint", a.AuthURL}, {"token_endpoint", a.TokenURL}}
	for _, endpoint := range endpoints {
		if endpoint[1] == "" {
			continue
		}
		if err := f.requireHTTPS(ctx, endpoint[1], endpoint[0]); err != nil {
			return err
		}
	}
	return nil
}
