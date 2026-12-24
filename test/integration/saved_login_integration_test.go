//go:build integration

package integration_test

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/getfusi/mini/internal/auth"
	"github.com/getfusi/mini/internal/auth/authtest"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
	"github.com/getfusi/mini/internal/testutil"
)

func TestIntegrationSavedLogin_callWithAnExpiredLogin_renewsItOnceAndSavesIt(t *testing.T) {
	t.Parallel()
	setup := newOAuthSetup(t, authtest.OAuthMCPServerParams{})
	setup.saveLogin(
		t,
		&oauth2.Token{AccessToken: "stored-access", RefreshToken: "r1", Expiry: time.Now().Add(-time.Hour)},
	)

	_, stderr, code := runCLI(t, setup.cfg, "call", "svc", "getData", "{}")

	if code != 0 {
		t.Fatalf("mini call exited %d, want 0 after a refresh; stderr:\n%s", code, stderr)
	}
	if hits := setup.tokens.Hits.Load(); hits != 1 {
		t.Errorf("token endpoint hits = %d, want 1", hits)
	}
	login, err := auth.LoadLogin(setup.cfg, "svc")
	if err != nil || login.Token.AccessToken != setup.tokens.AccessToken {
		t.Errorf("saved login = %+v, %v; want the refreshed access token", login, err)
	}
}

type unusableLoginCase struct {
	name         string
	prepare      func(*testing.T, oauthSetup)
	triesRenewal bool
	alsoLs       bool
	want         string
}

var unusableLoginCases = []unusableLoginCase{
	{
		name: "no login set up",
		prepare: func(t *testing.T, s oauthSetup) {
			configtest.WriteServer(t, s.cfg, config.ServerConfig{Name: "svc", Transport: "http", URL: s.upstream.URL})
		},
		want: "mini: svc needs a login; run `mini login svc`\n",
	},
	{
		name:    "no saved login",
		prepare: func(*testing.T, oauthSetup) {},
		want:    "mini: svc is not logged in; run `mini login svc`\n",
	},
	{
		name: "expired with no refresh token",
		prepare: func(t *testing.T, s oauthSetup) {
			s.saveLogin(t, &oauth2.Token{AccessToken: "old", Expiry: time.Now().Add(-time.Hour)})
		},
		want: "mini: svc needs a new login; run `mini login svc`: no refresh token stored for svc\n",
	},
	{
		name: "refresh refused",
		prepare: func(t *testing.T, s oauthSetup) {
			s.saveLogin(t, &oauth2.Token{AccessToken: "old", RefreshToken: "r1", Expiry: time.Now().Add(-time.Hour)})
			s.tokens.RespondWith(http.StatusBadRequest, `{"error":"invalid_grant"}`)
		},
		triesRenewal: true,
		alsoLs:       true,
		want:         "mini: svc needs a new login (the provider refused to renew it); run `mini login svc`\n",
	},
	{
		name: "refresh failed for now",
		prepare: func(t *testing.T, s oauthSetup) {
			s.saveLogin(t, &oauth2.Token{AccessToken: "old", RefreshToken: "r1", Expiry: time.Now().Add(-time.Hour)})
			s.tokens.Status.Store(http.StatusServiceUnavailable)
		},
		triesRenewal: true,
		want:         "mini: couldn't renew the login for svc, try again: 503 Service Unavailable\n",
	},
	{
		// The upstream turns away only the server's own token, so this failure shows mini sent that one.
		name: "a token of its own turned away, over a saved login",
		prepare: func(t *testing.T, s oauthSetup) {
			s.saveLogin(
				t,
				&oauth2.Token{AccessToken: "stored-access", RefreshToken: "r1", Expiry: time.Now().Add(-time.Hour)},
			)
			s.sendOwnToken(t, "old")
		},
		want: "mini: svc turned mini away (401): check the token in SERVER_FILE\n",
	},
}

func TestIntegrationSavedLogin_aLoginMiniCantUse_isOneLineNamingTheFix(t *testing.T) {
	t.Parallel()
	for _, tc := range unusableLoginCases {
		commands := [][]string{{"call", "svc", "getData", "{}"}}
		if tc.alsoLs {
			commands = append(commands, []string{"ls", "svc"})
		}
		for _, args := range commands {
			t.Run(tc.name+"/"+args[0], func(t *testing.T) {
				t.Parallel()
				runUnusableLoginCase(t, tc, args)
			})
		}
	}
}

func runUnusableLoginCase(t *testing.T, tc unusableLoginCase, args []string) {
	t.Helper()
	setup := newOAuthSetup(t, authtest.OAuthMCPServerParams{RevokedAccessToken: "old"})
	tc.prepare(t, setup)

	_, stderr, code := runCLI(t, setup.cfg, args...)

	want := strings.ReplaceAll(tc.want, "SERVER_FILE", config.ServerPath(setup.cfg, "svc"))
	if code != 1 || stderr != want {
		t.Errorf("mini %s exited %d with stderr:\n%s\nwant exit 1 with:\n%s", args[0], code, stderr, want)
	}
	if hits := setup.tokens.Hits.Load(); (hits > 0) != tc.triesRenewal {
		t.Errorf("token endpoint hits = %d; want a renewal tried: %t", hits, tc.triesRenewal)
	}
}

func TestIntegrationSavedLogin_callWithAnExpiringLoginItCantRenewYet_succeedsQuietly(t *testing.T) {
	t.Parallel()
	setup := newOAuthSetup(t, authtest.OAuthMCPServerParams{})
	setup.saveLogin(t, &oauth2.Token{AccessToken: "expiring", RefreshToken: "r1", Expiry: time.Now().Add(time.Minute)})
	setup.tokens.Status.Store(http.StatusServiceUnavailable)

	_, stderr, code := runCLI(t, setup.cfg, "call", "svc", "getData", "{}")

	if code != 0 || stderr != "" || setup.tokens.Hits.Load() == 0 {
		t.Errorf("mini call exited %d after %d refresh tries with stderr:\n%s\nwant exit 0 after a try, and no stderr",
			code, setup.tokens.Hits.Load(), stderr)
	}
}

func TestIntegrationSavedLogin_aRenewedLoginMiniCantSave_saysTheNextCommandMayNeedALogin(t *testing.T) {
	t.Parallel()
	setup := newOAuthSetup(t, authtest.OAuthMCPServerParams{})
	setup.saveLogin(t, &oauth2.Token{AccessToken: "old", RefreshToken: "r1", Expiry: time.Now().Add(-time.Hour)})
	received, release := setup.tokens.HoldNextRequest()
	t.Cleanup(release)
	_, exited, output := startCLICommand(t, setup.cfg, []string{"call", "svc", "getData", "{}"})
	testutil.WaitForReceive(t, received, "token refresh before making the directory read-only")
	internal := filepath.Join(setup.cfg, "internal")
	if err := os.Chmod(internal, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		os.Chmod(internal, 0o700) //nolint:errcheck // lets the temp dir's removal see an error instead
	})

	release()
	err := testutil.WaitForReceive(t, exited, "call to finish")
	stderr := output.String()
	if err != nil || strings.Count(stderr, "\n") != 1 ||
		!strings.HasPrefix(stderr, "mini: renewed the login for svc but couldn't save it: ") ||
		!strings.HasSuffix(stderr, ": permission denied. The next command may ask you to log in again.\n") {
		t.Errorf(
			"mini call returned %v with stderr:\n%s\nwant exit 0 and one line saying the login wasn't saved",
			err,
			stderr,
		)
	}
}

func TestIntegrationSavedLogin_ctrlCWhileALoginIsBeingRenewed_endsTheCommandAtOnce(t *testing.T) {
	t.Parallel()
	// Only call catches Ctrl-C; Go's default handling ends ls, status and test, so their rows guard against a
	// change that starts catching it there.
	for _, args := range [][]string{{"call", "svc", "getData", "{}"}, {"ls", "svc"}, {"status"}, {"test"}} {
		t.Run(args[0], func(t *testing.T) {
			t.Parallel()
			stderr := interruptDuringATokenRefresh(t, args...)
			if strings.Contains(stderr, "login") {
				t.Errorf("mini %s, interrupted, printed a login problem:\n%s", args[0], stderr)
			}
		})
	}
}

func interruptDuringATokenRefresh(t *testing.T, args ...string) string {
	t.Helper()
	setup := newOAuthSetup(t, authtest.OAuthMCPServerParams{})
	setup.saveLogin(t, &oauth2.Token{AccessToken: "old", RefreshToken: "r1", Expiry: time.Now().Add(-time.Hour)})
	refreshing, release := setup.tokens.HoldNextRequest()
	t.Cleanup(release)
	mini, exited, stderr := startCLICommand(t, setup.cfg, args)

	testutil.WaitForReceive(t, refreshing, "mini "+args[0]+" to start a token refresh")
	if err := mini.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	select {
	case <-exited:
	case <-time.After(3 * time.Second):
		t.Fatalf("mini %s still running 3s after Ctrl-C during a token refresh", args[0])
	}
	return stderr.String()
}

func startCLICommand(t *testing.T, cfg string, args []string) (*exec.Cmd, <-chan error, *strings.Builder) {
	t.Helper()
	mini := exec.Command(miniBin, cliArgs(cfg, args)...)
	stderr := &strings.Builder{}
	mini.Stderr = stderr
	if err := mini.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- mini.Wait() }()
	t.Cleanup(func() { mini.Process.Kill() }) //nolint:errcheck // it has exited unless the test failed first
	return mini, exited, stderr
}

func (s oauthSetup) saveLogin(t *testing.T, token *oauth2.Token) {
	t.Helper()
	sc, err := config.LoadServer(s.cfg, "svc")
	if err != nil {
		t.Fatal(err)
	}
	authtest.SaveToken(t, authtest.TokenFile{ConfigDir: s.cfg, ServerName: "svc", Server: sc, Token: token})
}

func (s oauthSetup) sendOwnToken(t *testing.T, token string) {
	t.Helper()
	sc, err := config.LoadServer(s.cfg, "svc")
	if err != nil {
		t.Fatal(err)
	}
	sc.Headers = map[string]string{"Authorization": "Bearer " + token}
	configtest.WriteServer(t, s.cfg, sc)
}
