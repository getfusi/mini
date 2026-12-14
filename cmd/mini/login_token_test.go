//go:build test

package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/getfusi/mini/internal/auth"
	"github.com/getfusi/mini/internal/auth/authtest"
	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
	"github.com/getfusi/mini/internal/testutil"
	"github.com/getfusi/mini/internal/transport"
)

func TestInjectToken_expiredToken_refreshSendsCanonicalResource(t *testing.T) {
	tokenEp := newTestTokenEndpoint(t)

	dir := t.TempDir()
	sc := &config.ServerConfig{
		Name: "srv",
		Auth: &config.AuthConfig{
			Type:     config.AuthTypeOAuth2,
			ClientID: "client",
			TokenURL: tokenEp.TokenURL(),
		},
		URL: "HTTPS://Example.COM:443/mcp",
	}
	expired := &oauth2.Token{
		AccessToken:  "expired",
		RefreshToken: "old-refresh",
		Expiry:       time.Now().Add(-time.Hour),
	}
	authtest.SaveToken(t, authtest.TokenFile{ConfigDir: dir, ServerName: "srv", Server: *sc, Token: expired})

	injectToken(context.Background(), dir, sc)

	const wantResource = "https://example.com/mcp"
	tokenEp.Mu.Lock()
	got := tokenEp.LastResource
	tokenEp.Mu.Unlock()
	if got != wantResource {
		t.Errorf("resource = %q, want %q", got, wantResource)
	}
	if sc.Headers["Authorization"] == "" {
		t.Error("expected Authorization header to be set after refresh")
	}
}

func TestInjectToken_loginForAnotherServerURL_isNotSentOrRefreshed(t *testing.T) {
	tokenEp := newTestTokenEndpoint(t)
	dir := t.TempDir()
	sc := &config.ServerConfig{
		Name: "srv",
		Auth: &config.AuthConfig{Type: config.AuthTypeOAuth2, ClientID: "client", TokenURL: tokenEp.TokenURL()},
		URL:  "https://moved.example.com/mcp",
	}
	madeFor := *sc
	madeFor.URL = "https://example.com/mcp"
	authtest.SaveToken(t, authtest.TokenFile{
		ConfigDir: dir, ServerName: "srv", Server: madeFor,
		Token: &oauth2.Token{AccessToken: "old", RefreshToken: "r", Expiry: time.Now().Add(-time.Hour)},
	})

	injectToken(context.Background(), dir, sc)

	if got := sc.Headers["Authorization"]; got != "" {
		t.Errorf("Authorization = %q, want none for a login made for another URL", got)
	}
	if hits := tokenEp.Hits.Load(); hits != 0 {
		t.Errorf("token endpoint hits = %d, want 0", hits)
	}
}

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

		if got != "linear needs you to sign in: run `mini auth linear`" {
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
