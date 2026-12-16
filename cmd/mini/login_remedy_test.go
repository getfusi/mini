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

func TestSignInRemedy_aBrowserLoginServerGetsTheLoginCommand(t *testing.T) {
	refused := fmt.Errorf(
		"http server/discover: status 401: %w",
		&transport.UnauthorizedError{WWWAuthenticate: `Bearer realm="OAuth"`},
	)
	for name, sc := range map[string]config.ServerConfig{
		"oauth":           {Name: "linear", Transport: "http", Auth: &config.AuthConfig{Type: config.AuthTypeOAuth2}},
		"nothing set yet": {Name: "linear", Transport: "http"},
	} {
		got := signInRemedy(signInRemedyParams{configDir: "/cfg", server: sc}, refused).Error()

		if got != "linear needs you to log in: run `mini login linear`" {
			t.Errorf("%s: signInRemedy = %q, want the sign-in command instead of the raw 401", name, got)
		}
	}
	other := errors.New("connection refused")
	p := signInRemedyParams{configDir: "/cfg", server: config.ServerConfig{Name: "linear"}}
	if got := signInRemedy(p, other); !errors.Is(got, other) || got.Error() != other.Error() {
		t.Error("signInRemedy changed an error that isn't about signing in")
	}
}

func TestSignInRemedy_aServerWithItsOwnTokenPointsToTheTokenNotToMiniAuth(t *testing.T) {
	refused := &transport.UnauthorizedError{WWWAuthenticate: "Bearer"}
	for name, sc := range map[string]config.ServerConfig{
		"bearer auth": {Name: "github", Auth: &config.AuthConfig{Type: config.AuthTypeBearer, Token: "${GITHUB_TOKEN}"}},
		"header":      {Name: "github", Headers: map[string]string{"Authorization": "Bearer ${GITHUB_TOKEN}"}},
	} {
		got := signInRemedy(signInRemedyParams{configDir: "/cfg", server: sc}, refused).Error()

		want := "github turned mini away (401): check the token in " + config.ServerPath("/cfg", "github")
		if got != want {
			t.Errorf("%s: signInRemedy = %q, want %q", name, got, want)
		}
	}
}

func TestSignInRemedy_aStaticHeaderOnAnOAuthServerPointsToTheToken(t *testing.T) {
	sc := config.ServerConfig{
		Name: "linear", Transport: "http", URL: "https://mcp.linear.app/mcp",
		Auth:    &config.AuthConfig{Type: config.AuthTypeOAuth2},
		Headers: map[string]string{"Authorization": "Bearer lin_api_x"},
	}

	got := signInRemedy(signInRemedyParams{configDir: "/cfg", server: sc}, &transport.UnauthorizedError{}).Error()

	if !strings.Contains(got, "check the token in "+config.ServerPath("/cfg", "linear")) {
		t.Errorf("signInRemedy = %q, want it to point to linear's token, which is what mini sent", got)
	}
}

func TestLoginProblem_saysTheProvidersSentenceWithoutTheContextAbove(t *testing.T) {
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
			transport.ReauthorizationError("svc", errors.New("refresh token: invalid_grant")),
			"svc needs a new login; run `mini login svc`: refresh token: invalid_grant",
		},
		{"refresh failed for now", transient, "couldn't renew the login for svc, try again: 503 Service Unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			listed := fmt.Errorf("list tools from svc: %w", tc.cause)

			got := loginProblem("svc", listed)

			if got.Error() != tc.want || !errors.Is(got, tc.cause) {
				t.Errorf(
					"loginProblem = %q (wraps the cause: %t), want %q wrapping it",
					got,
					errors.Is(got, tc.cause),
					tc.want,
				)
			}
		})
	}
}
