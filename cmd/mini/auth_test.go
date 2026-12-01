package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/getfusi/mini/internal/auth"
	"github.com/getfusi/mini/internal/auth/authtest"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
	"github.com/getfusi/mini/internal/mcptest"
	"github.com/getfusi/mini/internal/testutil"
	"github.com/getfusi/mini/internal/transport"
)

func oauthServerWithBrowserCmd(cmd string) config.ServerConfig {
	return config.ServerConfig{Auth: &config.AuthConfig{Type: config.AuthTypeOAuth2, BrowserCmd: cmd}}
}

func TestAuthOpener_usesPlatformDefaultWhenNeitherSet(t *testing.T) {
	var called bool
	orig := openBrowser
	openBrowser = func(_ auth.Browser, url string) error { called = true; return nil }
	t.Cleanup(func() { openBrowser = orig })

	opener := authOpener(&config.Config{}, config.ServerConfig{}, t.TempDir())
	_ = opener("http://example.com")
	if !called {
		t.Error("expected platform opener to be called when neither per-server nor global cmd is set")
	}
}

func TestAuthOpener_skipsPlatformDefaultWhenCmdSet(t *testing.T) {
	var called bool
	orig := openBrowser
	openBrowser = func(_ auth.Browser, url string) error { called = true; return nil }
	t.Cleanup(func() { openBrowser = orig })

	opener := authOpener(&config.Config{}, oauthServerWithBrowserCmd("echo"), t.TempDir())
	_ = opener("http://example.com")
	if called {
		t.Error("platform opener should not be called when per-server cmd is set")
	}
}

func TestAuthOpener_disabledSkipsAll(t *testing.T) {
	var called bool
	orig := openBrowser
	openBrowser = func(_ auth.Browser, url string) error { called = true; return nil }
	t.Cleanup(func() { openBrowser = orig })

	opener := authOpener(
		&config.Config{BrowserCommand: "global-cmd", DisableAuthBrowserOpen: true},
		oauthServerWithBrowserCmd("echo"),
		t.TempDir(),
	)
	if err := opener("http://example.com"); err != nil {
		t.Errorf("disabled opener returned error: %v", err)
	}
	if called {
		t.Error("platform opener should not be called when disabled")
	}
}

func TestPrintAuthResult(t *testing.T) {
	for _, tc := range []struct {
		name   string
		expiry time.Time
		want   string
	}{
		{"zero expiry", time.Time{}, "authorized x (no expiry)\n"},
		{"fixed expiry", time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC), "authorized x (expires 2030-01-02T03:04:05Z)\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := &bytes.Buffer{}
			printAuthResult(out, "x", tc.expiry)
			if out.String() != tc.want {
				t.Errorf("output = %q, want %q", out.String(), tc.want)
			}
		})
	}
}

func oauthServerFor(tokenServer *authtest.TokenServer) *config.ServerConfig {
	return &config.ServerConfig{
		Name: "svc", Transport: "http", URL: tokenServer.Srv.URL + "/mcp", Auth: tokenServer.AuthConfig(),
	}
}

func TestLogIn_savesTokenAndReportsSuccess(t *testing.T) {
	tokenServer := authtest.NewTokenServer(t)
	browserThat(t, func(authURL string) { authtest.CompleteAuthorization(t, authURL, "test-auth-code") })
	dir := t.TempDir()
	var out bytes.Buffer

	err := logIn(logInParams{configDir: dir, cfg: &config.Config{}, sc: oauthServerFor(tokenServer), out: &out})
	if err != nil {
		t.Fatalf("logIn: %v", err)
	}
	saved, err := auth.LoadLogin(dir, "svc")
	if err != nil || saved.Token.AccessToken != tokenServer.AccessToken {
		t.Errorf("saved token = %+v (err %v), want the token server's %q", saved, err, tokenServer.AccessToken)
	}
	if !strings.HasPrefix(out.String(), "authorized svc (") {
		t.Errorf("output = %q, want the authorized line for svc", out.String())
	}
}

func unreachableDaemon() (string, string, error) { return "", "", errors.New("no daemon in tests") }

func fakeLoginDaemon(t *testing.T, handler http.HandlerFunc) daemonLocator {
	t.Helper()
	socket := filepath.Join(testutil.ShortTempDir(t), "d.sock")
	testutil.StartUnixServer(t, socket, handler)
	return func() (string, string, error) { return socket, "test-token", nil }
}

func streamLoginLines(lines ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/x-ndjson")
		for _, line := range lines {
			fmt.Fprintln(w, line) //nolint:errcheck // a failed write shows as the test's missing line
		}
	}
}

const daemonLoginURL = `{"url":"https://as.example.com/authorize?state=s"}`

func TestLogIn_unreachableDaemonLogsInHere(t *testing.T) {
	tokenServer := authtest.NewTokenServer(t)
	browserThat(t, func(authURL string) { authtest.CompleteAuthorization(t, authURL, "test-auth-code") })
	dir := t.TempDir()

	err := logIn(logInParams{
		configDir: dir, cfg: &config.Config{}, sc: oauthServerFor(tokenServer), out: io.Discard,
		locateDaemon: unreachableDaemon,
	})

	if _, loadErr := auth.LoadLogin(dir, "svc"); err != nil || loadErr != nil {
		t.Errorf("logIn = %v, saved login error = %v; want the login run and saved here", err, loadErr)
	}
}

func TestLogIn_daemonLoginFailureIsReturnedWithoutLoggingInHere(t *testing.T) {
	refuse := func(w http.ResponseWriter, _ *http.Request) {
		testutil.WriteJSON(w, http.StatusUnprocessableEntity, map[string]any{
			"error": "login_failed", "message": "resolve oauth endpoints: boom",
		})
	}
	failed := `{"error":"login_failed","message":"auth flow: access_denied"}`
	for _, tc := range []struct {
		name   string
		daemon http.HandlerFunc
		want   string
	}{
		{"refused before the URL", refuse, "resolve oauth endpoints: boom"},
		{"failed outcome", streamLoginLines(daemonLoginURL, failed), "auth flow: access_denied"},
		{"stream ending without an outcome", streamLoginLines(daemonLoginURL), "login interrupted"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tokenServer := authtest.NewTokenServer(t)
			browserThat(t, func(string) {})
			var out bytes.Buffer

			err := logIn(logInParams{
				configDir: t.TempDir(), cfg: &config.Config{}, sc: oauthServerFor(tokenServer), out: &out,
				locateDaemon: fakeLoginDaemon(t, tc.daemon),
			})

			if err == nil || err.Error() != tc.want {
				t.Errorf("logIn = %v, want %q", err, tc.want)
			}
			if out.Len() > 0 || tokenServer.Hits.Load() != 0 {
				t.Errorf(
					"output %q, token server hit %d times; want no output and no login here",
					out.String(),
					tokenServer.Hits.Load(),
				)
			}
		})
	}
}

func TestLogIn_DisabledServer_SaysHowToEnableIt(t *testing.T) {
	browserThat(t, func(string) {})
	dir := t.TempDir()
	sc := oauthServerFor(authtest.NewTokenServer(t))
	sc.Enabled = new(false)
	var out bytes.Buffer

	err := logIn(logInParams{
		configDir: dir, cfg: &config.Config{}, sc: sc, out: &out,
		locateDaemon: fakeLoginDaemon(t, streamLoginLines(daemonLoginURL, `{"ok":true}`)),
	})

	want := "note: svc is disabled; you can log in now, but mini won't connect to it until you remove " +
		"`enabled: false` from " + config.ServerPath(dir, "svc") + "\nauthorized svc (no expiry)\n"
	if err != nil || out.String() != want {
		t.Errorf("logIn = %v, output %q; want %q", err, out.String(), want)
	}
}

func TestLogIn_daemonConnectErrorIsPrintedAfterAuthorized(t *testing.T) {
	for _, tc := range []struct {
		name     string
		retrying string
		want     string
	}{
		{
			name: "mini keeps retrying", retrying: "true",
			want: "mini couldn't connect to svc yet (initialize: boom) and will keep retrying; check with `mini status`\n",
		},
		{name: "mini stopped trying", retrying: "false", want: "connecting to svc failed: initialize: boom\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			browserThat(t, func(string) {})
			authorized := `{"ok":true,"expires":"2030-01-02T03:04:05Z","connect_error":"initialize: boom","connect_retrying":` +
				tc.retrying + `}`
			var out bytes.Buffer

			err := logIn(logInParams{
				configDir:    t.TempDir(),
				cfg:          &config.Config{},
				sc:           oauthServerFor(authtest.NewTokenServer(t)),
				out:          &out,
				locateDaemon: fakeLoginDaemon(t, streamLoginLines(daemonLoginURL, authorized)),
			})

			want := "authorized svc (expires 2030-01-02T03:04:05Z)\n" + tc.want
			if err != nil || out.String() != want {
				t.Errorf("logIn = %v, output %q; want %q", err, out.String(), want)
			}
		})
	}
}

func TestSayLoginCancelled(t *testing.T) {
	t.Run("ctrl-c says so, then exits", func(t *testing.T) {
		interrupts := make(chan os.Signal, 1)
		interrupts <- os.Interrupt
		var out bytes.Buffer
		exited := false

		sayLoginCancelled(interrupts, &out, func() { exited = true })

		if out.String() != "\nLogin cancelled.\n" || !exited {
			t.Errorf("printed %q, exited %v; want Login cancelled. and an exit", out.String(), exited)
		}
	})
}

func TestPrintAuthorizationFailure(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{
			name: "the daemon's explanation, already saying how to retry",
			err:  errors.New("The provider is unavailable right now.\nTry again later. To sign in again, run:\n  mini auth svc"),
			want: "note: automatic authorization failed:\n  The provider is unavailable right now.\n" +
				"  Try again later. To sign in again, run:\n    mini auth svc\n",
		},
		{
			name: "an error no page explained",
			err:  errors.New("login interrupted"),
			want: "note: automatic authorization failed:\n  login interrupted\n  To sign in again, run:\n    mini auth svc\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer

			printAuthorizationFailure(&out, "svc", tc.err)

			if out.String() != tc.want {
				t.Errorf("printed %q, want %q", out.String(), tc.want)
			}
		})
	}
}

func TestLoadOAuthServerAndConfig_findsTheLoginOfAServerMiniHasNotConnectedTo(t *testing.T) {
	signIn := testutil.Serve(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("WWW-Authenticate", "Bearer")
		w.WriteHeader(http.StatusUnauthorized)
	})
	dir := t.TempDir()
	configtest.WriteServer(t, dir, config.ServerConfig{Name: "svc", Transport: "http", URL: signIn.URL})

	_, sc, err := loadOAuthServerAndConfig(
		t.Context(),
		oauthServerLookup{configDir: dir, name: "svc", warnings: io.Discard},
	)

	if err != nil || sc.Auth == nil || sc.Auth.Type != config.AuthTypeOAuth2 {
		t.Errorf("loadOAuthServerAndConfig = %+v, %v; want svc found to sign in through a browser", sc, err)
	}
}

func TestLoadOAuthServerAndConfig_aServerWithoutALoginSaysWhereItsTokenGoes(t *testing.T) {
	open := mcptest.NewHTTP(t, mcptest.Upstream{})
	dir := t.TempDir()
	configtest.WriteServer(t, dir, config.ServerConfig{Name: "svc", Transport: "http", URL: open.URL})

	_, _, err := loadOAuthServerAndConfig(
		t.Context(),
		oauthServerLookup{configDir: dir, name: "svc", warnings: io.Discard},
	)

	if err == nil || !strings.Contains(err.Error(), "doesn't sign in through a browser") ||
		!strings.Contains(err.Error(), config.ServerPath(dir, "svc")) {
		t.Errorf("loadOAuthServerAndConfig = %v, want it to say svc has no browser login and name its file", err)
	}
}

func TestLoadOAuthServerAndConfig_anUnreachableServerSaysSoNotThatItHasNoLogin(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedURL := "http://" + listener.Addr().String() + "/mcp"
	listener.Close() //nolint:errcheck // the closed port is the point
	dir := t.TempDir()
	configtest.WriteServer(t, dir, config.ServerConfig{Name: "svc", Transport: "http", URL: closedURL})

	_, _, err = loadOAuthServerAndConfig(
		t.Context(),
		oauthServerLookup{configDir: dir, name: "svc", warnings: io.Discard},
	)

	want := "couldn't check how svc signs in: Nothing is answering at " + closedURL +
		". Check the URL, or start the server. Its settings are in " + config.ServerPath(dir, "svc")
	if err == nil || err.Error() != want {
		t.Errorf("loadOAuthServerAndConfig = %v, want %q", err, want)
	}
}

func TestLoadOAuthServerAndConfig_aServerThatAnswersWithAnErrorSaysWhatItAnswered(t *testing.T) {
	refusing := testutil.Serve(t, func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "bad request\nsecond line", http.StatusBadRequest)
	})
	dir := t.TempDir()
	configtest.WriteServer(t, dir, config.ServerConfig{Name: "svc", Transport: "http", URL: refusing.URL})

	_, _, err := loadOAuthServerAndConfig(
		t.Context(),
		oauthServerLookup{configDir: dir, name: "svc", warnings: io.Discard},
	)

	want := "svc answered with status 400 when mini checked how it signs in; check its URL in " +
		config.ServerPath(dir, "svc")
	if err == nil || err.Error() != want {
		t.Errorf("loadOAuthServerAndConfig = %v, want %q", err, want)
	}
}

func TestLoadOAuthServerAndConfig_aServerWithHeadersIsNotProbed(t *testing.T) {
	var requests atomic.Int64
	counted := testutil.Serve(t, func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusUnauthorized)
	})
	dir := t.TempDir()
	configtest.WriteServer(t, dir, config.ServerConfig{
		Name: "svc", Transport: "http", URL: counted.URL, Headers: map[string]string{"X-Api-Key": "k"},
	})

	_, _, err := loadOAuthServerAndConfig(
		t.Context(),
		oauthServerLookup{configDir: dir, name: "svc", warnings: io.Discard},
	)

	if err == nil || !strings.Contains(err.Error(), "doesn't sign in through a browser") || requests.Load() != 0 {
		t.Errorf("loadOAuthServerAndConfig = %v after %d requests; want no probe: its own header is its sign-in",
			err, requests.Load())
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

func TestWithLoginToken_leavesTheCallersConfigAsWritten(t *testing.T) {
	dir := t.TempDir()
	headers := map[string]string{"X-Team": "a"}
	sc := config.ServerConfig{
		Name: "svc", Transport: "http", URL: "https://mcp.example.com/mcp",
		Auth: &config.AuthConfig{Type: config.AuthTypeOAuth2}, Headers: headers,
	}
	saved := &auth.Login{
		ServerURL: sc.URL, Resource: sc.URL, Issuer: "https://as.example.com", TokenURL: "https://as.example.com/token",
		Client: auth.LoginClient{ID: "mini"},
		Token:  &oauth2.Token{AccessToken: "tok", Expiry: time.Now().Add(time.Hour)},
	}
	if err := auth.SaveLogin(dir, "svc", saved); err != nil {
		t.Fatal(err)
	}

	sent := withLoginToken(t.Context(), dir, sc)

	if sent.Headers["Authorization"] != "Bearer tok" || len(headers) != 1 || !sc.UsesOAuthLogin() {
		t.Errorf("sent headers %v, caller's headers %v; want the token sent and the caller's config unchanged",
			sent.Headers, headers)
	}
}
