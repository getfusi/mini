//go:build test

package server_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/auth/authtest"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
	"github.com/getfusi/mini/internal/mcptest"
	"github.com/getfusi/mini/internal/server"
	"github.com/getfusi/mini/internal/testutil"
)

func TestLoginAction_e2e_issuerSpelling(t *testing.T) {
	for name, tc := range map[string]issuerSpellingCase{
		"published xn-- issuer": {
			serverHost: "bücher.example", metadataHost: "xn--bcher-kva.example", publishesResource: true,
		},
		"published Unicode issuer": {
			serverHost: "bücher.example", metadataHost: "bücher.example", publishesResource: true,
		},
		"derived xn-- issuer": {serverHost: "bücher.example", metadataHost: "xn--bcher-kva.example"},
		"derived issuer rejects Unicode spelling": {
			serverHost: "bücher.example", metadataHost: "bücher.example", wantError: issuerMismatch,
		},
		"derived issuer preserves ASCII capitals": {serverHost: "VENDOR.example", metadataHost: "VENDOR.example"},
		"lookalike cannot claim vendor issuer": {
			serverHost: "lİnear.example", metadataHost: "linear.example", wantError: issuerMismatch,
		},
		"lookalike cannot claim vendor resource": {
			serverHost: "lİnear.example", metadataHost: "linear.example", publishesResource: true, wantError: "does not contain server",
		},
	} {
		t.Run(name, func(t *testing.T) { checkLoginIssuerSpelling(t, tc) })
	}
}

const issuerMismatch = "authorization server metadata issuer mismatch"

type issuerSpellingCase struct {
	serverHost, metadataHost string
	publishesResource        bool
	wantError                string
}

func checkLoginIssuerSpelling(t *testing.T, tc issuerSpellingCase) {
	t.Helper()
	testutil.UseLocalDNS(t)
	tokens := authtest.NewTokenServer(t)
	var claimedOrigin string
	upstream := newSelfIssuingMCPServer(t, selfIssuingParams{
		tokens: tokens, claimedOrigin: &claimedOrigin, publishesResource: tc.publishesResource,
	})
	claimedOrigin = atHost(upstream.URL, tc.metadataHost)
	srv := newLoginServer(t, atHost(upstream.URL, tc.serverHost)+"/mcp")
	if tc.wantError != "" {
		checkIssuerLoginRefused(t, srv, tc.wantError)
		checkNoTokenExchange(t, upstream, tokens)
		return
	}
	completeLoginAction(t, srv, "svc")
	srv.WaitForLogins()
	if srv.ToolCount("svc") == 0 {
		t.Error("svc has no tools, want it connected with the token from its login")
	}
}

func checkIssuerLoginRefused(t *testing.T, srv *server.Server, wantError string) {
	t.Helper()
	reply := toolResultText(t, serve(t, srv, callTool("config", map[string]any{"action": "login", "server": "svc"})))
	var started struct{ URL string }
	if json.Unmarshal([]byte(reply), &started) == nil && started.URL != "" {
		t.Errorf("login action returned an authorization URL, want refusal containing %q", wantError)
		authtest.CompleteAuthorization(t, started.URL, "test-code")
		srv.WaitForLogins()
	} else if !strings.Contains(reply, wantError) {
		t.Errorf("login action = %q, want refusal containing %q", reply, wantError)
	}
}

func checkNoTokenExchange(t *testing.T, upstream *mcptest.Server, tokens *authtest.TokenServer) {
	t.Helper()
	if hits := tokens.Hits.Load(); hits != 0 {
		t.Errorf("token endpoint was called %d times, want no exchange", hits)
	}
	for _, r := range upstream.Requests() {
		if r.Header.Get("Authorization") != "" {
			t.Error("the server received Authorization after login should have been refused")
			return
		}
	}
}

func newLoginServer(t *testing.T, url string) *server.Server {
	t.Helper()
	dir := t.TempDir()
	configtest.WriteServer(t, dir, config.ServerConfig{
		Name: "svc", URL: url, Auth: &config.AuthConfig{Type: "oauth2", ClientID: "test-client"},
	})
	cfg := config.DefaultConfig()
	cfg.DisableLoginBrowserOpen = true
	return newTestServer(t, server.Params{Config: cfg, ConfigDir: dir})
}

type selfIssuingParams struct {
	tokens            *authtest.TokenServer
	claimedOrigin     *string
	publishesResource bool
}

func newSelfIssuingMCPServer(t *testing.T, p selfIssuingParams) *mcptest.Server {
	t.Helper()
	return mcptest.NewHTTP(t, mcptest.Upstream{
		Tools: pingTools,
		Authorize: func(r mcptest.Request) bool {
			return r.Header.Get("Authorization") == "Bearer "+p.tokens.AccessToken
		},
		Intercept: p.serveMetadata,
	})
}

func (p selfIssuingParams) serveMetadata(w http.ResponseWriter, r *http.Request) bool {
	switch {
	case p.publishesResource && strings.HasPrefix(r.URL.Path, "/.well-known/oauth-protected-resource"):
		testutil.WriteJSON(w, http.StatusOK, authtest.ProtectedResource{
			Resource: *p.claimedOrigin + "/mcp", AuthorizationServers: []string{*p.claimedOrigin},
		})
	case r.URL.Path == "/.well-known/oauth-authorization-server":
		testutil.WriteJSON(w, http.StatusOK, map[string]any{
			"issuer": *p.claimedOrigin, "authorization_endpoint": *p.claimedOrigin + "/authorize",
			"token_endpoint": p.tokens.TokenURL(), "code_challenge_methods_supported": []string{"S256"},
		})
	case strings.HasPrefix(r.URL.Path, "/.well-known/"):
		http.NotFound(w, r)
	default:
		return false
	}
	return true
}
