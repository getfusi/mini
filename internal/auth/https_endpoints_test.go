//go:build test

package auth_test

import (
	"strings"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/getfusi/mini/internal/auth"
	"github.com/getfusi/mini/internal/auth/authtest"
	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/config"
)

const asMetaPath = "/.well-known/oauth-authorization-server"

func serveASEndpoints(t *testing.T, endpoints map[string]any) string {
	t.Helper()
	endpoints["code_challenge_methods_supported"] = []string{"S256"}
	return authtest.ServeASMeta(t, asMetaPath, endpoints).URL
}

func requireHTTPSRefusal(t *testing.T, err error, shown string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), shown+" must use https") {
		t.Fatalf("err = %v, want a refusal naming %s and saying it must use https", err, shown)
	}
	if strings.Contains(err.Error(), "SECRET") {
		t.Errorf("err = %v, which shows the URL's query; name it by transport.DisplayURL", err)
	}
}

func TestDiscoverAndApply_PublicHTTPTokenEndpoint_Refused(t *testing.T) {
	origin := serveASEndpoints(t, map[string]any{
		"authorization_endpoint": "https://as.example.invalid/authorize",
		"token_endpoint":         "http://as.example.invalid/token?key=SECRET",
	})
	a := &config.AuthConfig{Type: config.AuthTypeOAuth2}

	_, err := auth.DiscoverAndApply(t.Context(), origin+"/mcp", a)

	requireHTTPSRefusal(t, err, "token_endpoint http://as.example.invalid/token")
}

func TestDiscover_PublicHTTPIssuer_RefusedBeforeFetchingMetadata(t *testing.T) {
	prm := &authtest.ProtectedResource{AuthorizationServers: []string{"http://as.example.invalid/tenant?key=SECRET"}}
	resource := authtest.ServeProtectedResource(t, "/.well-known/oauth-protected-resource/mcp", prm).URL + "/mcp"
	prm.Resource = resource

	_, err := auth.Discover(t.Context(), resource)

	requireHTTPSRefusal(t, err, "issuer http://as.example.invalid/tenant")
}

func TestResolveEndpoints_PublicHTTPRegistrationEndpoint_RefusedBeforeRegistering(t *testing.T) {
	origin := serveASEndpoints(t, map[string]any{
		"authorization_endpoint": "https://as.example.invalid/authorize",
		"token_endpoint":         "https://as.example.invalid/token",
		"registration_endpoint":  "http://as.example.invalid/register?key=SECRET",
	})
	sc := config.ServerConfig{URL: origin + "/mcp", Auth: &config.AuthConfig{Type: config.AuthTypeOAuth2}}

	_, err := auth.ResolveEndpoints(t.Context(), &sc, auth.BeginLoginParams{
		ConfigDir: t.TempDir(), ServerName: "srv", Clock: clock.System(),
	})

	requireHTTPSRefusal(t, err, "registration_endpoint http://as.example.invalid/register")
}

func TestRefresh_PublicHTTPTokenEndpoint_RefusedBeforeSendingRefreshToken(t *testing.T) {
	ac := &config.AuthConfig{Type: config.AuthTypeOAuth2, TokenURL: "http://as.example.invalid/token?key=SECRET"}
	expired := &oauth2.Token{AccessToken: "old", RefreshToken: "r", Expiry: time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)}

	_, err := auth.Refresh(t.Context(), refreshParams(t, config.ServerConfig{Auth: ac}, expired))

	requireHTTPSRefusal(t, err, "token_endpoint http://as.example.invalid/token")
}

func TestLoginAndRefresh_AnAgentAddedHTTPServer_Refused(t *testing.T) {
	ac := &config.AuthConfig{
		Type: config.AuthTypeOAuth2, ClientID: "client",
		AuthURL: "https://as.example.invalid/authorize", TokenURL: "https://as.example.invalid/token",
	}
	sc := config.ServerConfig{Name: "svc", URL: "http://mcp.example.invalid/mcp?key=SECRET", AgentAdded: true, Auth: ac}
	expired := &oauth2.Token{AccessToken: "old", RefreshToken: "r", Expiry: time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)}

	_, loginErr := auth.BeginLogin(t.Context(), sc, auth.BeginLoginParams{
		ConfigDir: t.TempDir(), ServerName: "svc", Clock: clock.System(),
	})
	_, refreshErr := auth.Refresh(t.Context(), refreshParams(t, sc, expired))

	for name, err := range map[string]error{"login": loginErr, "refresh": refreshErr} {
		if err == nil || !strings.Contains(err.Error(), "use its https:// address") ||
			strings.Contains(err.Error(), "SECRET") {
			t.Errorf("%s = %v, want it refused with advice to use https and no key", name, err)
		}
	}
}

func TestBeginLogin_aLoginPageMiniCantName_isRefusedOnlyForAnAgentAddedServer(t *testing.T) {
	auth.UseLoopbackEndpoints()
	t.Cleanup(auth.ResetEndpointValidation)
	for name, agentAdded := range map[string]bool{"agent-added": true, "user-added": false} {
		t.Run(name, func(t *testing.T) {
			origin := serveASEndpoints(t, map[string]any{
				"authorization_endpoint": "https://accounts.example(verified)/authorize",
				"token_endpoint":         "https://as.example.invalid/token",
			})
			sc := config.ServerConfig{
				Name: "svc", URL: origin + "/mcp", AgentAdded: agentAdded,
				Auth: &config.AuthConfig{Type: config.AuthTypeOAuth2, ClientID: "client"},
			}

			login, err := auth.BeginLogin(t.Context(), sc, auth.BeginLoginParams{
				ConfigDir: t.TempDir(), ServerName: "svc", Clock: clock.System(),
			})

			if login != nil {
				login.Close()
			}
			if !agentAdded {
				if err != nil {
					t.Errorf("BeginLogin = %v, want a login", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "can't name for certain") {
				t.Errorf("BeginLogin = %v, want it refused for its address", err)
			}
		})
	}
}

// The test server is itself a loopback http issuer, so every case also covers that issuer.
func TestDiscoverAndApply_HTTPSOrLoopbackEndpoints_Accepted(t *testing.T) {
	cases := map[string]map[string]any{
		"https": {
			"authorization_endpoint": "https://as.example.invalid/authorize",
			"token_endpoint":         "https://as.example.invalid/token",
		},
		"loopback http": {
			"authorization_endpoint": "http://localhost:1/authorize",
			"token_endpoint":         "http://[::1]:1/token",
		},
	}
	auth.UseLoopbackEndpoints()
	t.Cleanup(auth.ResetEndpointValidation)
	for name, endpoints := range cases {
		t.Run(name, func(t *testing.T) {
			origin := serveASEndpoints(t, endpoints)
			a := &config.AuthConfig{Type: config.AuthTypeOAuth2}

			if _, err := auth.DiscoverAndApply(t.Context(), origin+"/mcp", a); err != nil {
				t.Fatalf("DiscoverAndApply with %s issuer %s: %v", name, origin, err)
			}
			if a.TokenURL != endpoints["token_endpoint"] {
				t.Errorf("TokenURL = %q, want %q", a.TokenURL, endpoints["token_endpoint"])
			}
		})
	}
}
