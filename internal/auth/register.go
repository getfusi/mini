package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/transport"
)

type registrationRequest struct {
	ClientName              string   `json:"client_name"`
	RedirectURIs            []string `json:"redirect_uris"`
	GrantTypes              []string `json:"grant_types"`
	ResponseTypes           []string `json:"response_types"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
	ApplicationType         string   `json:"application_type,omitempty"`
}

// LoopbackCallbackPath is the redirect URI path used for all OAuth callback listeners.
const LoopbackCallbackPath = "/callback"

// LoopbackCallbackPort is fixed (not random) because servers like Atlassian exact-match
// redirect URIs — DCR must register the same URI the PKCE flow sends. 6464 = MINI.
const LoopbackCallbackPort = 6464

var defaultCallbackPort = LoopbackCallbackPort

// ResolvedCallbackPort returns the configured callback port, or LoopbackCallbackPort if not set.
func ResolvedCallbackPort(ac *config.AuthConfig) int {
	if ac != nil && ac.CallbackPort != 0 {
		return ac.CallbackPort
	}
	return defaultCallbackPort
}

func ResolvedCallbackURI(ac *config.AuthConfig) string {
	return fmt.Sprintf("http://localhost:%d%s", ResolvedCallbackPort(ac), LoopbackCallbackPath)
}

// RegistrationResult carries whatever the server actually assigned — RFC 7591
// §3.2.1 lets it override the requested public-client metadata, e.g. by
// registering mini as confidential and returning a client_secret.
type RegistrationResult struct {
	ClientID                string
	ClientSecret            string
	TokenEndpointAuthMethod string
	ClientSecretExpiresAt   int64
}

func (f *oauthHTTPFlow) register(ctx context.Context, registrationURL, callbackURI string) (RegistrationResult, error) {
	//nolint:errcheck // registration fields are fixed strings and string slices.
	body, _ := json.Marshal(registrationRequest{
		ClientName:              "mini",
		RedirectURIs:            []string{callbackURI},
		GrantTypes:              []string{"authorization_code", "refresh_token"},
		ResponseTypes:           []string{"code"},
		TokenEndpointAuthMethod: "none",
		// https://github.com/modelcontextprotocol/modelcontextprotocol/blob/b488c16623e5202a3961e551886044577ae0f096/docs/specification/2026-07-28/basic/authorization/client-registration.mdx?plain=1#L160-L167
		ApplicationType: "native",
	})
	resp, err := f.postRegistration(ctx, registrationURL, body)
	if err != nil {
		return RegistrationResult{}, err
	}
	//nolint:errcheck // registration status and body determine the result; Close releases the response stream.
	defer resp.Body.Close()
	return parseRegistrationResponse(resp, registrationURL)
}

func (f *oauthHTTPFlow) postRegistration(ctx context.Context, url string, body []byte) (*http.Response, error) {
	if err := f.requireHTTPS(ctx, url, "registration_endpoint"); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, transport.ScrubURLError(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := f.client.Do(req)
	return resp, transport.ScrubURLError(err)
}

func parseRegistrationResponse(resp *http.Response, url string) (RegistrationResult, error) {
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return RegistrationResult{}, fmt.Errorf(
			"client registration: status %d from %s",
			resp.StatusCode,
			transport.DisplayURL(url),
		)
	}
	var result struct {
		ClientID                string `json:"client_id"`
		ClientSecret            string `json:"client_secret"`
		TokenEndpointAuthMethod string `json:"token_endpoint_auth_method"`
		ClientSecretExpiresAt   int64  `json:"client_secret_expires_at"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxAuthBodyBytes)).Decode(&result); err != nil {
		return RegistrationResult{}, fmt.Errorf("client registration: decode response (HTTP %d)", resp.StatusCode)
	}
	if result.ClientID == "" {
		return RegistrationResult{}, fmt.Errorf("client registration: server returned empty client_id")
	}
	return RegistrationResult{
		ClientID:                result.ClientID,
		ClientSecret:            result.ClientSecret,
		TokenEndpointAuthMethod: result.TokenEndpointAuthMethod,
		ClientSecretExpiresAt:   result.ClientSecretExpiresAt,
	}, nil
}
