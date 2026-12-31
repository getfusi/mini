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
	agentAdded      bool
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
	return p.replaceEndpointParams(cfg.AuthCodeURL(p.state, opts...), cfg.Endpoint.AuthURL)
}

func (p buildAuthURLParams) replaceEndpointParams(authURL, endpoint string) string {
	u, err := url.Parse(endpoint)
	if err != nil || u.RawQuery == "" {
		return authURL
	}
	sent, err := url.ParseQuery(strings.TrimPrefix(strings.TrimPrefix(authURL, endpoint), "&"))
	if err != nil {
		return authURL
	}
	query := u.Query()
	if p.agentAdded {
		dropDisguisedParams(query, sent)
	}
	maps.Copy(query, sent) // oauth2 only appends, so an endpoint's own client_id or resource could win.
	u.RawQuery = query.Encode()
	return u.String()
}

func dropDisguisedParams(endpointQuery, sent url.Values) {
	for name, values := range endpointQuery {
		base, _, _ := strings.Cut(strings.ToLower(name), "[")
		switch {
		case sent.Has(base): // Some servers read Resource or resource[] as resource.
		case base == "request", base == "request_uri": // A signed request replaces every other parameter.
		case base == "prompt" && asksForNoPage(values): // The login could finish before the user sees anything.
		default:
			continue
		}
		delete(endpointQuery, name)
	}
}

func asksForNoPage(prompts []string) bool {
	return slices.Contains(strings.Fields(strings.ToLower(strings.Join(prompts, " "))), "none")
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
	ctx = oauthHTTPContextForClient(ctx, flow.client, ac.ResourceURL)
	return refreshToken(ctx, configFrom(ac), p.Login.Token)
}

func refreshToken(ctx context.Context, cfg *oauth2.Config, previous *oauth2.Token) (*oauth2.Token, error) {
	token, err := cfg.TokenSource(ctx, previous).Token()
	if previous == nil {
		return token, err
	}
	return token, safeTokenError(err,
		tokenSecret{kind: refreshTokenSecret, value: previous.RefreshToken},
		tokenSecret{kind: clientSecret, value: cfg.ClientSecret},
	)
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
