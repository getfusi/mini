//go:build test

package auth_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/getfusi/mini/internal/auth"
	"github.com/getfusi/mini/internal/auth/authtest"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/testutil"
)

func TestRefresh_expiredToken_returnsNewTokenAndSendsResource(t *testing.T) {
	mock := authtest.NewTokenServer(t)
	dir := t.TempDir()
	token := pkceToken(t, mock.AuthConfig())
	if err := saveLogin(t, saveLoginParams{
		ConfigDir:  dir,
		ServerName: "srv",
		Token:      token,
	}); err != nil {
		t.Fatal(err)
	}
	saved, _ := auth.LoadLogin(dir, "srv")
	loaded := saved.Token
	loaded.Expiry = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	mock.AccessToken = "refreshed-access-token"
	ac := mock.AuthConfig()
	ac.ResourceURL = "https://resource.example.com/mcp"
	newTok, err := auth.Refresh(context.Background(), refreshParams(t, config.ServerConfig{Auth: ac}, loaded))
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	mock.Mu.Lock()
	refreshed, resourceValues := mock.Refreshed, mock.ResourceValues
	mock.Mu.Unlock()
	if !refreshed {
		t.Error("expected /token to be called with grant_type=refresh_token")
	}
	if newTok.AccessToken != "refreshed-access-token" {
		t.Errorf("access token = %q, want %q", newTok.AccessToken, "refreshed-access-token")
	}
	if len(resourceValues) != 1 || resourceValues[0] != ac.ResourceURL {
		t.Errorf("resource values = %q, want [%q]", resourceValues, ac.ResourceURL)
	}
}

func TestRefresh_sendsTheClientSecretVerbatim(t *testing.T) {
	t.Setenv("MINI_TEST_LOCAL_SECRET", "must-not-be-sent")
	mock := authtest.NewTokenServer(t)
	ac := mock.AuthConfig()
	ac.ClientSecret = "${MINI_TEST_LOCAL_SECRET}"
	ac.TokenEndpointAuthMethod = "client_secret_post"
	expired := &oauth2.Token{AccessToken: "old", RefreshToken: "r", Expiry: time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)}

	if _, err := auth.Refresh(
		context.Background(),
		refreshParams(t, config.ServerConfig{Auth: ac}, expired),
	); err != nil {
		t.Fatalf("Refresh: %v", err)
	}

	mock.Mu.Lock()
	defer mock.Mu.Unlock()
	if mock.LastSecret != "${MINI_TEST_LOCAL_SECRET}" {
		t.Errorf(
			"client_secret sent = %q; auth must never expand a value, since it may come from the server",
			mock.LastSecret,
		)
	}
}

const (
	fakeTokenSecret    = "fake-token-id+/&"
	fakeClientSecret   = "fake-client-secret!"
	tokenFailureStatus = "422 Unprocessable Entity"
)

var tokenErrorFormats = []string{"json", "text", "oauth"}

func TestRefresh_tokenErrorsHideCredentials(t *testing.T) {
	for _, format := range tokenErrorFormats {
		t.Run(format, func(t *testing.T) {
			server := tokenErrorServer(t, format, "refresh_token")
			ac := &config.AuthConfig{
				ClientID: "client", ClientSecret: fakeClientSecret, TokenURL: server.URL,
				TokenEndpointAuthMethod: "client_secret_post",
			}
			token := &oauth2.Token{
				AccessToken:  "expired",
				RefreshToken: fakeTokenSecret,
				Expiry:       time.Now().Add(-time.Hour),
			}
			_, err := auth.Refresh(t.Context(), refreshParams(t, config.ServerConfig{Auth: ac}, token))
			assertSafeTokenError(t, err, safeTokenErrorWant{format: format, tokenLabel: "[refresh token hidden]"})
		})
	}
}

func TestExchangeCode_tokenErrorsHideCredentials(t *testing.T) {
	for _, format := range tokenErrorFormats {
		t.Run(format, func(t *testing.T) {
			server := tokenErrorServer(t, format, "code")
			ac := &config.AuthConfig{
				ClientID:                "client",
				ClientSecret:            fakeClientSecret,
				AuthURL:                 server.URL + "/authorize",
				TokenURL:                server.URL,
				TokenEndpointAuthMethod: "client_secret_post",
			}
			login := authtest.StartLoginWithClient(t, ac, auth.LoginClient{
				ID: ac.ClientID, Secret: fakeClientSecret, Configured: true,
			})
			authtest.CompleteAuthorization(t, login.AuthURL(), fakeTokenSecret)
			assertSafeTokenError(t, waitForLogin(t, login), safeTokenErrorWant{
				format: format, tokenLabel: "[login code hidden]", verifier: "[login verifier hidden]",
			})
		})
	}
}

func tokenErrorServer(t *testing.T, format, tokenField string) *httptest.Server {
	t.Helper()
	return testutil.Serve(t, func(w http.ResponseWriter, r *http.Request) {
		token, secret := r.FormValue(tokenField), r.FormValue("client_secret")
		if token != fakeTokenSecret || secret != fakeClientSecret {
			t.Error("token endpoint did not receive the expected fake credentials")
		}
		verifier := r.FormValue("code_verifier")
		echo := strings.TrimSpace("request dump: " + token + " " + secret + " " + verifier)
		switch format {
		case "oauth":
			testutil.WriteJSON(w, http.StatusUnprocessableEntity, map[string]string{
				"error": "invalid_client",
				"error_description": "check client settings:\t" + echo + "\x1b[2K\nhttps://example.test/help?token=" + url.QueryEscape(
					token,
				) + "&key=private-query",
				"error_uri": "https://example.test/errors/" + url.QueryEscape(
					token,
				) + "/" + r.FormValue(
					"code_verifier",
				),
			})
		case "json":
			testutil.WriteJSON(
				w,
				http.StatusUnprocessableEntity,
				map[string]string{"detail": echo},
			)
		case "text":
			http.Error(w, echo, http.StatusUnprocessableEntity)
		}
	})
}

type safeTokenErrorWant struct {
	format, tokenLabel, verifier string
}

func assertSafeTokenError(t *testing.T, err error, want safeTokenErrorWant) {
	t.Helper()
	var refusal *oauth2.RetrieveError
	if !errors.As(err, &refusal) || refusal.Response == nil ||
		refusal.Response.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("token error = %v, want an OAuth retrieve error with HTTP 422", err)
	}
	if len(refusal.Body) != 0 || strings.Contains(err.Error(), "Response:") {
		t.Errorf("token failure retained the raw response: %q (body: %q)", err, refusal.Body)
	}
	if want.format == "oauth" {
		assertSafeOAuthDetails(t, refusal, want)
		return
	}
	if refusal.ErrorDescription != "" || refusal.ErrorURI != "" {
		t.Errorf("uncoded token failure returned OAuth fields: %q, %q", refusal.ErrorDescription, refusal.ErrorURI)
	}
	detail := "request dump: " + want.tokenLabel + " [client secret hidden]"
	if want.verifier != "" {
		detail += " " + want.verifier
	}
	if want.format == "json" {
		detail = `{"detail":"` + detail + `"}`
	}
	testutil.ErrorContains(t, err, tokenFailureStatus+". The provider said: "+`"`+detail+`"`)
}

func assertSafeOAuthDetails(t *testing.T, refusal *oauth2.RetrieveError, want safeTokenErrorWant) {
	t.Helper()
	if refusal.ErrorCode != "invalid_client" {
		t.Errorf("OAuth error code = %q, want invalid_client", refusal.ErrorCode)
	}
	description := "check client settings: request dump: " + want.tokenLabel + " [client secret hidden]"
	if want.verifier != "" {
		description += " " + want.verifier
	}
	description += `\x1b[2K https://example.test/help`
	if refusal.ErrorDescription != description {
		t.Errorf("OAuth description = %q, want %q", refusal.ErrorDescription, description)
	}
	wantURI := "https://example.test/errors/" + want.tokenLabel + "/" + want.verifier
	if refusal.ErrorURI != wantURI {
		t.Errorf("OAuth error URI = %q, want %q", refusal.ErrorURI, wantURI)
	}
}

func TestRefresh_tokenErrorBodyCleaning(t *testing.T) {
	for _, tc := range tokenBodyCases() {
		t.Run(tc.name, func(t *testing.T) {
			server := testutil.Serve(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", tc.contentType)
				w.WriteHeader(http.StatusUnprocessableEntity)
				_, _ = w.Write([]byte(tc.body))
			})
			err := refreshRejectedToken(t, &config.AuthConfig{ClientID: "client", TokenURL: server.URL})
			want := "oauth2: cannot fetch token: " + tokenFailureStatus
			if tc.detail != "" {
				want += ". The provider said: " + `"` + tc.detail + `"`
			}
			if err == nil || err.Error() != want {
				t.Errorf("token error = %v, want %s", err, want)
			}
		})
	}
}

type tokenBodyCase struct {
	name, contentType, body, detail string
}

func tokenBodyCases() []tokenBodyCase {
	prefix := strings.Repeat("é", 293) + " "
	encoded, _ := json.Marshal(fakeTokenSecret)
	escaped := string(encoded[1 : len(encoded)-1])
	return []tokenBodyCase{
		{name: "secret straddles rune limit", body: prefix + fakeTokenSecret, detail: prefix + "[refre…"},
		{name: "lowercase URL escapes", body: "bad: fake-token-id%2b%2f%26", detail: "bad: [refresh token hidden]"},
		{name: "JSON escapes", body: "bad: " + escaped, detail: "bad: [refresh token hidden]"},
		{
			name:   "JSON escaped slash",
			body:   "bad: " + strings.ReplaceAll(escaped, "/", `\/`),
			detail: "bad: [refresh token hidden]",
		},
		{name: "HTML", contentType: "Text/HTML; charset=utf-8", body: "<html>internal error</html>"},
		{name: "blank", body: " \n\t"},
	}
}

func TestRefresh_basicTokenErrorLabelsClientSecret(t *testing.T) {
	for _, tc := range []struct{ name, secret, label string }{
		{"19 characters", fakeClientSecret, "[client secret hidden]"},
		{"20 characters", fakeTokenSecret + "x7Qa", "[client secret hidden, ends in x7Qa]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ac := &config.AuthConfig{
				ClientID: "fake: client/+", ClientSecret: tc.secret, TokenEndpointAuthMethod: "client_secret_basic",
			}
			provider := testutil.Serve(t, func(w http.ResponseWriter, r *http.Request) {
				user, password, ok := r.BasicAuth()
				if !ok || user != url.QueryEscape(ac.ClientID) || password != url.QueryEscape(tc.secret) {
					t.Error("provider did not receive the expected Basic credentials")
				}
				http.Error(
					w,
					"bad client: "+r.Header.Get("Authorization")+" "+tc.secret,
					http.StatusUnprocessableEntity,
				)
			})
			ac.TokenURL = provider.URL
			err := refreshRejectedToken(t, ac)
			want := "oauth2: cannot fetch token: " + tokenFailureStatus + `. The provider said: "bad client: Basic ` + tc.label + " " + tc.label + `"`
			if err == nil || err.Error() != want {
				t.Errorf("token error = %v, want %s", err, want)
			}
		})
	}
}

func refreshRejectedToken(t *testing.T, ac *config.AuthConfig) error {
	t.Helper()
	token := &oauth2.Token{AccessToken: "expired", RefreshToken: fakeTokenSecret, Expiry: time.Now().Add(-time.Hour)}
	_, err := auth.Refresh(t.Context(), refreshParams(t, config.ServerConfig{Auth: ac}, token))
	return err
}

func TestRefresh_malformedSuccessHidesReflectedToken(t *testing.T) {
	const fakeNumericToken = "99999999999999999999123"
	server := testutil.Serve(t, func(w http.ResponseWriter, r *http.Request) {
		testutil.WriteJSON(w, http.StatusOK, map[string]string{"expires_in": r.FormValue("refresh_token")})
	})
	ac := &config.AuthConfig{ClientID: "client", TokenURL: server.URL}
	token := &oauth2.Token{AccessToken: "expired", RefreshToken: fakeNumericToken, Expiry: time.Now().Add(-time.Hour)}

	_, err := auth.Refresh(t.Context(), refreshParams(t, config.ServerConfig{Auth: ac}, token))

	if err != nil && strings.Contains(err.Error(), fakeNumericToken) {
		t.Errorf("malformed token response exposed the refresh token: %v", err)
	}
	testutil.ErrorContains(t, err, "cannot parse token response")
}

func TestRefresh_redirectResponse_failsWithoutFollowing(t *testing.T) {
	targetCalled := false
	target := testutil.Serve(t, func(http.ResponseWriter, *http.Request) {
		targetCalled = true
	})
	redirect := testutil.Serve(t, func(w http.ResponseWriter, _ *http.Request) {
		http.Redirect(w, &http.Request{}, target.URL, http.StatusTemporaryRedirect)
	})

	ac := &config.AuthConfig{ClientID: "client", TokenURL: redirect.URL}
	token := &oauth2.Token{AccessToken: "expired", RefreshToken: "refresh", Expiry: time.Now().Add(-time.Hour)}
	if _, err := auth.Refresh(
		context.Background(),
		refreshParams(t, config.ServerConfig{Auth: ac}, token),
	); err == nil {
		t.Fatal("expected redirected token refresh to fail")
	}
	if targetCalled {
		t.Error("token refresh followed redirect")
	}
}

func TestRefresh_authStyleFallback_sendsResourceOnBothAttempts(t *testing.T) {
	var resources []string
	tokenServer := testutil.Serve(t, func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		resources = append(resources, r.Form["resource"]...)
		if _, _, basic := r.BasicAuth(); basic {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.FormValue("client_id") != "client" || r.FormValue("client_secret") != "secret" {
			http.Error(w, "missing client credentials", http.StatusUnauthorized)
			return
		}
		testutil.WriteJSON(w, http.StatusOK, map[string]any{
			"access_token": "new-access", "refresh_token": "rotated-refresh", "token_type": "Bearer",
		})
	})
	const resource = "https://resource.example.com/mcp"
	ac := &config.AuthConfig{
		ClientID: "client", ClientSecret: "secret", TokenURL: tokenServer.URL, ResourceURL: resource,
	}
	token := &oauth2.Token{AccessToken: "expired", RefreshToken: "old-refresh", Expiry: time.Now().Add(-time.Hour)}
	got, err := auth.Refresh(context.Background(), refreshParams(t, config.ServerConfig{Auth: ac}, token))
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if got.RefreshToken != "rotated-refresh" {
		t.Fatalf("refresh token = %q, want rotated token", got.RefreshToken)
	}
	if len(resources) != 2 || resources[0] != resource || resources[1] != resource {
		t.Fatalf("resource values = %q, want resource on both auth-style attempts", resources)
	}
}

func TestExchangeCode_withResourceURL_sendsResourceToTokenEndpoint(t *testing.T) {
	var capturedResourceValues []string
	tokenSrv := testutil.Serve(t, func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if r.FormValue("grant_type") == "authorization_code" {
			capturedResourceValues = r.Form["resource"]
		}
		testutil.WriteJSON(w, http.StatusOK, map[string]any{
			"access_token": "tok", "refresh_token": "ref", "token_type": "Bearer", "expires_in": 3600,
		})
	})

	const resourceURL = "https://resource.example.com/mcp"
	ac := &config.AuthConfig{
		Type:        "oauth2",
		ClientID:    "client",
		AuthURL:     tokenSrv.URL + "/authorize",
		TokenURL:    tokenSrv.URL + "/token",
		ResourceURL: resourceURL,
	}
	token := pkceToken(t, ac)
	if token.AccessToken != "tok" {
		t.Errorf("access token = %q, want tok", token.AccessToken)
	}
	if len(capturedResourceValues) != 1 || capturedResourceValues[0] != resourceURL {
		t.Errorf("resource values at token endpoint = %q, want [%q]", capturedResourceValues, resourceURL)
	}
}

func refreshParams(t *testing.T, sc config.ServerConfig, token *oauth2.Token) auth.RefreshParams {
	t.Helper()
	if sc.URL == "" {
		sc.URL = "https://8.8.8.8/mcp"
		if sc.Auth.ResourceURL != "" {
			sc.URL = sc.Auth.ResourceURL
		}
		sc.AgentAdded = true
	}
	return auth.RefreshParams{Server: sc, Login: authtest.LoginFor(t, sc, token)}
}
