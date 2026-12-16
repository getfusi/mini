//go:build test

package main

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"golang.org/x/oauth2"

	"github.com/getfusi/mini/internal/auth/provider"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/transport"
)

func TestLoginRemedy_aBrowserLoginServerGetsTheLoginCommand(t *testing.T) {
	refused := fmt.Errorf(
		"http server/discover: status 401: %w",
		&transport.UnauthorizedError{WWWAuthenticate: `Bearer realm="OAuth"`},
	)
	for name, sc := range map[string]config.ServerConfig{
		"oauth":           {Name: "linear", Transport: "http", Auth: &config.AuthConfig{Type: config.AuthTypeOAuth2}},
		"nothing set yet": {Name: "linear", Transport: "http"},
	} {
		got := loginRemedy(loginRemedyParams{configDir: "/cfg", server: sc}, refused).Error()

		if got != "linear needs a login; run `mini login linear`" {
			t.Errorf("%s: loginRemedy = %q, want the login command instead of the raw 401", name, got)
		}
	}
	p := loginRemedyParams{configDir: "/cfg", server: config.ServerConfig{Name: "linear"}}
	if got := loginRemedy(p, errors.New("connection refused")); got != nil {
		t.Errorf("loginRemedy = %v for an error that isn't about a login, want nil", got)
	}
}

func TestLoginRemedy_aServerWithItsOwnTokenPointsToTheTokenNotToMiniLogin(t *testing.T) {
	refused := &transport.UnauthorizedError{WWWAuthenticate: "Bearer"}
	for name, sc := range map[string]config.ServerConfig{
		"bearer auth": {Name: "github", Auth: &config.AuthConfig{Type: config.AuthTypeBearer, Token: "${GITHUB_TOKEN}"}},
		"header":      {Name: "github", Headers: map[string]string{"Authorization": "Bearer ${GITHUB_TOKEN}"}},
	} {
		got := loginRemedy(loginRemedyParams{configDir: "/cfg", server: sc}, refused).Error()

		want := "github turned mini away (401): check the token in " + config.ServerPath("/cfg", "github")
		if got != want {
			t.Errorf("%s: loginRemedy = %q, want %q", name, got, want)
		}
	}
}

func TestLoginRemedy_aStaticHeaderOnAnOAuthServerPointsToTheToken(t *testing.T) {
	sc := config.ServerConfig{
		Name: "linear", Transport: "http", URL: "https://mcp.linear.app/mcp",
		Auth:    &config.AuthConfig{Type: config.AuthTypeOAuth2},
		Headers: map[string]string{"Authorization": "Bearer lin_api_x"},
	}

	got := loginRemedy(loginRemedyParams{configDir: "/cfg", server: sc}, &transport.UnauthorizedError{}).Error()

	if !strings.Contains(got, "check the token in "+config.ServerPath("/cfg", "linear")) {
		t.Errorf("loginRemedy = %q, want it to point to linear's token, which is what mini sent", got)
	}
}

func TestLoginRemedy_aLoginTheProviderCantUseIsOneLineWithoutTheContextAbove(t *testing.T) {
	transient := fmt.Errorf(
		"svc: %w (transient): %w",
		provider.ErrTransientRefresh,
		&oauth2.RetrieveError{Response: &http.Response{Status: "503 Service Unavailable"}},
	)
	for _, tc := range []struct {
		name  string
		cause error
		want  string
	}{
		{"not logged in", transport.NotLoggedInError("svc"), "svc is not logged in; run `mini login svc`"},
		{
			"refresh refused",
			transport.ReauthorizationError("svc", fmt.Errorf("refresh token: %w", &oauth2.RetrieveError{ErrorCode: "invalid_grant"})),
			"svc needs a new login (the provider refused to renew it); run `mini login svc`",
		},
		{
			"no refresh token",
			transport.ReauthorizationError("svc", errors.New("no refresh token stored for svc")),
			"svc needs a new login; run `mini login svc`: no refresh token stored for svc",
		},
		{"refresh failed for now", transient, "couldn't renew the login for svc, try again: 503 Service Unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			listed := fmt.Errorf("list tools from svc: %w", tc.cause)

			got := loginRemedy(loginRemedyParams{server: config.ServerConfig{Name: "svc"}}, listed)

			if got.Error() != tc.want || !errors.Is(got, tc.cause) {
				t.Errorf(
					"loginRemedy = %q (wraps the cause: %t), want %q wrapping it",
					got,
					errors.Is(got, tc.cause),
					tc.want,
				)
			}
		})
	}
}
