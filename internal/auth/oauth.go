package auth

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"golang.org/x/oauth2"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/transport"
)

func configFrom(ac *config.AuthConfig) *oauth2.Config {
	return &oauth2.Config{
		ClientID:     ac.ClientID,
		ClientSecret: ac.ClientSecret,
		Scopes:       ac.Scopes,
		Endpoint: oauth2.Endpoint{
			AuthURL:   ac.AuthURL,
			TokenURL:  ac.TokenURL,
			AuthStyle: tokenAuthStyle(ac),
		},
	}
}

func tokenAuthStyle(ac *config.AuthConfig) oauth2.AuthStyle {
	switch ac.TokenEndpointAuthMethod {
	case "client_secret_basic":
		return oauth2.AuthStyleInHeader
	case "client_secret_post", "none":
		return oauth2.AuthStyleInParams
	case "":
		if ac.ClientSecret == "" {
			return oauth2.AuthStyleInParams
		}
	}
	return oauth2.AuthStyleAutoDetect
}

func oauthHTTPContextForClient(ctx context.Context, base *http.Client, resourceURL string) context.Context {
	if resourceURL == "" {
		return context.WithValue(ctx, oauth2.HTTPClient, base)
	}
	client := *base
	client.Transport = resourceTransport{base: effectiveTransport(base), resourceURL: resourceURL}
	return context.WithValue(ctx, oauth2.HTTPClient, &client)
}

func effectiveTransport(c *http.Client) http.RoundTripper {
	if c.Transport == nil {
		return http.DefaultTransport
	}
	return c.Transport
}

type resourceTransport struct {
	base        http.RoundTripper
	resourceURL string
}

func (t resourceTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Body == nil {
		return t.base.RoundTrip(req)
	}
	body, err := io.ReadAll(req.Body)
	req.Body.Close() //nolint:errcheck // the read error is authoritative; this source is no longer used
	if err != nil {
		return nil, err
	}
	values, err := url.ParseQuery(string(body))
	if err != nil {
		return nil, err
	}
	values.Set("resource", t.resourceURL)
	body = []byte(values.Encode())
	clone := req.Clone(req.Context())
	clone.Body = io.NopCloser(bytes.NewReader(body))
	clone.ContentLength = int64(len(body))
	clone.GetBody = func() (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(body)), nil
	}
	return t.base.RoundTrip(clone)
}

// ClientMetadataURL is mini's CIMD client_id. GitHub Pages serves it as application/json; strict
// authorization servers reject the text/plain that raw.githubusercontent.com would serve.
const ClientMetadataURL = "https://mini.getfusi.com/oauth/client-metadata.json"

type buildAuthURLParams struct {
	state, verifier string
	resourceURL     string
	extraAuthParams map[string]string
}

func buildAuthURL(cfg *oauth2.Config, p buildAuthURLParams) string {
	// ExtraAuthParams first so computed security params (resource, code_challenge) always win.
	var opts []oauth2.AuthCodeOption
	for k, v := range p.extraAuthParams {
		opts = append(opts, oauth2.SetAuthURLParam(k, v))
	}
	opts = append(opts, oauth2.S256ChallengeOption(p.verifier))
	if p.resourceURL != "" {
		opts = append(opts, oauth2.SetAuthURLParam("resource", p.resourceURL))
	}
	return withoutEndpointOverrides(cfg.AuthCodeURL(p.state, opts...), cfg.Endpoint.AuthURL)
}

// withoutEndpointOverrides is needed because oauth2 appends mini's parameters after the endpoint's own query, where
// a second client_id or resource could win. It also drops prompt=none, which lets a login finish without a page.
func withoutEndpointOverrides(authURL, endpoint string) string {
	u, err := url.Parse(endpoint)
	if err != nil || u.RawQuery == "" {
		return authURL
	}
	kept := u.Query()
	if slices.ContainsFunc(kept["prompt"], func(v string) bool { return slices.Contains(strings.Fields(v), "none") }) {
		kept.Del("prompt")
	}
	// A server that supports signed requests reads every parameter from these instead of from mini's.
	kept.Del("request")
	kept.Del("request_uri")
	sent, err := url.ParseQuery(strings.TrimPrefix(strings.TrimPrefix(authURL, endpoint), "&"))
	if err != nil {
		return authURL
	}
	maps.Copy(kept, sent)
	u.RawQuery = kept.Encode()
	return u.String()
}

type RefreshParams struct {
	Server config.ServerConfig
	Login  *Login
}

// Refresh exchanges a refresh token while preserving its issuer, endpoint and client binding.
func Refresh(ctx context.Context, p RefreshParams) (*oauth2.Token, error) {
	if err := p.Login.MatchesConfig(p.Server); err != nil {
		return nil, mismatchedLogin(err)
	}
	if err := refuseCleartextServer(p.Server); err != nil {
		return nil, err
	}
	flow := newOAuthHTTPFlow(ctx, p.Server)
	defer flow.closeIdleConnections()
	if flow.origin != nil {
		if err := flow.validateRefreshBinding(ctx, p); err != nil {
			return nil, err
		}
	}
	ac := p.Login.RefreshConfig(p.Server.Auth)
	if err := flow.requireHTTPS(ctx, ac.TokenURL, "token_endpoint"); err != nil {
		return nil, err
	}
	src := configFrom(ac).TokenSource(oauthHTTPContextForClient(ctx, flow.client, ac.ResourceURL), p.Login.Token)
	token, err := src.Token()
	return token, transport.ScrubURLError(err)
}

func (f *oauthHTTPFlow) validateRefreshBinding(ctx context.Context, p RefreshParams) error {
	meta, err := f.discover(ctx, p.Server.URL)
	if err != nil {
		if errors.Is(err, errIssuerMismatch) {
			return mismatchedLogin(err)
		}
		return err
	}
	if meta.Issuer != p.Login.Issuer {
		return mismatchedLogin(fmt.Errorf("private OAuth refresh issuer differs from the saved issuer"))
	}
	if meta.Resource != p.Login.Resource {
		return mismatchedLogin(fmt.Errorf("private OAuth refresh resource differs from the saved audience"))
	}
	if p.Server.Auth != nil && p.Server.Auth.TokenURL == p.Login.TokenURL {
		return nil
	}
	if meta.TokenURL != p.Login.TokenURL {
		return mismatchedLogin(fmt.Errorf("private OAuth refresh token endpoint differs from the saved endpoint"))
	}
	return nil
}
