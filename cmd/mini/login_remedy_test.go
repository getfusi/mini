//go:build test

package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/getfusi/mini/internal/auth/provider"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/testutil"
	"github.com/getfusi/mini/internal/transport"
)

func TestLoginRemedy_aServerWithNoCredentialGetsTheStepThatWorks(t *testing.T) {
	refused := fmt.Errorf(
		"http server/discover: status 401: %w",
		&transport.UnauthorizedError{WWWAuthenticate: `Bearer realm="OAuth"`},
	)
	const github = "https://api.githubcopilot.com/mcp/"
	logIn := "svc needs a login; run `mini login svc`"
	addToken := "svc needs a token; add it to " + config.ServerPath("/cfg", "svc") +
		" as https://mini.getfusi.com/docs/logins/#tokens-and-api-keys shows"
	oauth := &config.AuthConfig{Type: config.AuthTypeOAuth2}
	ownApp := &config.AuthConfig{Type: config.AuthTypeOAuth2, ClientID: "own-app"}
	for _, tc := range []struct {
		name       string
		url        string
		auth       *config.AuthConfig
		agentAdded bool
		err        error
		want       string
	}{
		{name: "oauth", url: "https://mcp.linear.app/mcp", auth: oauth, err: refused, want: logIn},
		{name: "nothing set yet", url: "https://mcp.linear.app/mcp", auth: nil, err: refused, want: logIn},
		{name: "GitHub, nothing set yet", url: github, auth: nil, err: refused, want: addToken},
		{name: "GitHub, found to use OAuth", url: github, auth: oauth, err: transport.NotLoggedInError("svc"), want: addToken},
		{name: "GitHub, added by an agent", url: github, agentAdded: true, err: refused, want: addToken},
		{name: "GitHub, at another of its paths", url: github + "readonly", err: refused, want: addToken},
		{name: "GitHub with the user's own app", url: github, auth: ownApp, err: refused, want: logIn},
	} {
		sc := config.ServerConfig{Name: "svc", Transport: "http", URL: tc.url, Auth: tc.auth, AgentAdded: tc.agentAdded}

		got := loginRemedy(loginRemedyParams{configDir: "/cfg", server: sc}, tc.err).Error()

		if got != tc.want {
			t.Errorf("%s: loginRemedy = %q, want %q", tc.name, got, tc.want)
		}
	}
	p := loginRemedyParams{configDir: "/cfg", server: config.ServerConfig{Name: "linear"}}
	if got := loginRemedy(p, errors.New("connection refused")); got != nil {
		t.Errorf("loginRemedy = %v for an error that isn't about a login, want nil", got)
	}
}

func TestLoginRemedy_aServerWithItsOwnTokenPointsToTheTokenNotToMiniLogin(t *testing.T) {
	refused := &transport.UnauthorizedError{WWWAuthenticate: "Bearer"}
	const url = "https://api.githubcopilot.com/mcp/"
	for name, sc := range map[string]config.ServerConfig{
		"bearer auth": {
			Name: "github", Transport: "http", URL: url,
			Auth: &config.AuthConfig{Type: config.AuthTypeBearer, Token: "${GITHUB_TOKEN}"},
		},
		"header": {
			Name: "github", Transport: "http", URL: url,
			Headers: map[string]string{"Authorization": "Bearer ${GITHUB_TOKEN}"},
		},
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
		{
			"refresh timed out",
			fmt.Errorf(
				"svc: %w (transient): %w",
				provider.ErrTransientRefresh,
				&url.Error{Op: "Post", URL: "https://auth.example/token", Err: context.DeadlineExceeded},
			),
			"couldn't renew the login for svc in time, try again",
		},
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

func TestLoginRemedy_aRefreshCutShortByTheCommandsDeadlineSaysItRanOutOfTime(t *testing.T) {
	s := writeOAuthServerWithLogin(
		t,
		&oauth2.Token{AccessToken: "stored-access", RefreshToken: "r1", Expiry: time.Now().Add(-time.Hour)},
	)
	refreshing, release := s.token.HoldNextRequest()
	t.Cleanup(release)
	ctx, endCommand := context.WithCancelCause(context.Background())
	probe := probeWith(config.DefaultConfig(), s.configDir, newProviderRegistry(ctx))
	probed := make(chan error, 1)
	go func() {
		_, err := probe(ctx, s.server)
		probed <- err
	}()

	testutil.WaitForReceive(t, refreshing, "the token refresh to start")
	endCommand(context.DeadlineExceeded)
	err := testutil.WaitForReceive(t, probed, "the probe to end")

	if want := "couldn't renew the login for live in time, try again"; err == nil || err.Error() != want {
		t.Errorf("probe error = %v, want %q", err, want)
	}
}
