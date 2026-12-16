//go:build test

package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/auth"
	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
	"github.com/getfusi/mini/internal/testutil"
	"github.com/getfusi/mini/internal/transport"
)

func TestCLIRecordsScopeFailureForExplicitReauthorization(t *testing.T) {
	dir := t.TempDir()
	sc := config.ServerConfig{
		Name:      "srv",
		Transport: "http",
		URL:       "https://mcp.example.test/mcp",
		Auth:      &config.AuthConfig{Type: config.AuthTypeOAuth2},
	}
	configtest.WriteServer(t, dir, sc)
	failure := scopeFailureFromHTTP(t)

	recordAuthorizationFailure(dir, sc, failure)
	got, err := auth.LoadChallenge(dir, sc.Name, sc.URL)
	if err != nil {
		t.Fatal(err)
	}
	if got.StatusCode != http.StatusForbidden ||
		got.WWWAuthenticate != `Basic realm="private", Bearer error="insufficient_scope", scope="write"` {
		t.Fatalf("saved challenge = %#v", got)
	}
	if got.SavedAt.IsZero() {
		t.Fatal("saved challenge has no save time, so the next login would ignore it")
	}
}

func scopeFailureFromHTTP(t *testing.T) error {
	t.Helper()
	srv := testutil.Serve(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Add("WWW-Authenticate", `Basic realm="private"`)
		w.Header().Add("WWW-Authenticate", `Bearer error="insufficient_scope", scope="write"`)
		w.WriteHeader(http.StatusForbidden)
	})
	conn, err := transport.NewHTTPConnection(transport.HTTPConnectionConfig{URL: srv.URL, Clock: clock.System()})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_, err = conn.ListTools(context.Background())
	if err == nil {
		t.Fatal("scope failure unexpectedly succeeded")
	}
	return err
}

func TestCLIIgnoresNonOAuthFailures(t *testing.T) {
	dir := t.TempDir()
	sc := config.ServerConfig{
		Name:      "srv",
		Transport: "http",
		URL:       "https://mcp.example.test/mcp",
		Auth:      &config.AuthConfig{Type: config.AuthTypeOAuth2},
	}
	configtest.WriteServer(t, dir, sc)
	recordAuthorizationFailure(
		dir,
		sc,
		&transport.HTTPStatusError{StatusCode: http.StatusForbidden, WWWAuthenticate: `Basic realm="private"`},
	)
	if _, err := auth.LoadChallenge(dir, sc.Name, sc.URL); !auth.IsNotFound(err) {
		t.Fatalf("saved Basic challenge: %v", err)
	}
}

func TestCLIStaticTokenDoesNotRecordChallenge(t *testing.T) {
	dir := t.TempDir()
	sc := config.ServerConfig{
		Name: "srv",
		URL:  "https://mcp.example.test",
		Auth: &config.AuthConfig{Type: config.AuthTypeOAuth2, Token: "static"},
	}
	recordAuthorizationFailure(
		dir,
		sc,
		&transport.HTTPStatusError{
			StatusCode:      403,
			WWWAuthenticate: `Bearer error="insufficient_scope", scope="write"`,
		},
	)
	if _, err := auth.LoadChallenge(dir, sc.Name, sc.URL); !auth.IsNotFound(err) {
		t.Fatalf("static token challenge persisted: %v", err)
	}
}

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
