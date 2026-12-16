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
)

func (s oauthSetup) saveLogin(t *testing.T, token *oauth2.Token) {
	t.Helper()
	sc, err := config.LoadServer(s.cfg, "svc")
	if err != nil {
		t.Fatal(err)
	}
	authtest.SaveToken(t, authtest.TokenFile{ConfigDir: s.cfg, ServerName: "svc", Server: sc, Token: token})
}

func TestIntegrationAuth_callSendsTheServersOwnHeaderOverASavedLogin(t *testing.T) {
	t.Parallel()
	setup := newOAuthSetup(t, authtest.OAuthMCPServerParams{RevokedAccessToken: "stored-access"})
	sc, err := config.LoadServer(setup.cfg, "svc")
	if err != nil {
		t.Fatal(err)
	}
	sc.Headers = map[string]string{"Authorization": "Bearer pat-123"}
	configtest.WriteServer(t, setup.cfg, sc)
	setup.saveLogin(
		t,
		&oauth2.Token{AccessToken: "stored-access", RefreshToken: "r1", Expiry: time.Now().Add(time.Hour)},
	)

	_, stderr, code := runCLI(t, setup.cfg, "call", "svc", "getData", "{}")

	if code != 0 {
		t.Fatalf("mini call exited %d, want 0 with the hand-set header; stderr:\n%s", code, stderr)
	}
	if hits := setup.tokens.Hits.Load(); hits != 0 {
		t.Errorf("token endpoint hits = %d, want 0: the saved login isn't used", hits)
	}
}

func TestIntegrationAuth_callRefreshesALoginOnce(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		expiry  time.Duration
		revoked string
	}{
		{name: "rejected before it expires", expiry: time.Hour, revoked: "stored-access"},
		{name: "past its expiry", expiry: -time.Hour},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			setup := newOAuthSetup(t, authtest.OAuthMCPServerParams{RevokedAccessToken: tc.revoked})
			setup.saveLogin(t, &oauth2.Token{
				AccessToken: "stored-access", RefreshToken: "r1", Expiry: time.Now().Add(tc.expiry),
			})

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
		})
	}
}

func TestIntegrationAuth_aLoginMiniCantUse_isOneLineNamingTheFix(t *testing.T) {
	t.Parallel()
	expired := time.Now().Add(-time.Hour)
	for _, tc := range []struct {
		name  string
		token *oauth2.Token
		fail  func(*authtest.TokenServer)
		want  string
	}{
		{name: "no saved login", want: "mini: svc is not logged in; run `mini login svc`\n"},
		{
			name:  "expired with no refresh token",
			token: &oauth2.Token{AccessToken: "old", Expiry: expired},
			want:  "mini: svc needs a new login; run `mini login svc`: no refresh token stored for svc\n",
		},
		{
			name:  "refresh refused",
			token: &oauth2.Token{AccessToken: "old", RefreshToken: "r1", Expiry: expired},
			fail: func(tokens *authtest.TokenServer) {
				tokens.RespondWith(http.StatusBadRequest, `{"error":"invalid_grant"}`)
			},
			want: "mini: svc needs a new login; run `mini login svc`: refresh token: oauth2: \"invalid_grant\"\n",
		},
		{
			name:  "refresh failed for now",
			token: &oauth2.Token{AccessToken: "old", RefreshToken: "r1", Expiry: expired},
			fail:  func(tokens *authtest.TokenServer) { tokens.Status.Store(http.StatusServiceUnavailable) },
			want:  "mini: couldn't renew the login for svc, try again: 503 Service Unavailable\n",
		},
	} {
		for _, args := range [][]string{{"call", "svc", "getData", "{}"}, {"ls", "svc"}} {
			t.Run(tc.name+"/"+args[0], func(t *testing.T) {
				t.Parallel()
				setup := newOAuthSetup(t, authtest.OAuthMCPServerParams{RevokedAccessToken: "old"})
				if tc.token != nil {
					setup.saveLogin(t, tc.token)
				}
				if tc.fail != nil {
					tc.fail(setup.tokens)
				}

				_, stderr, code := runCLI(t, setup.cfg, args...)

				if code != 1 || stderr != tc.want {
					t.Errorf(
						"mini %s exited %d with stderr:\n%s\nwant exit 1 with:\n%s",
						args[0],
						code,
						stderr,
						tc.want,
					)
				}
			})
		}
	}
}

func TestIntegrationAuth_callWithAnExpiringLoginItCantRenewYet_succeedsQuietly(t *testing.T) {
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

func TestIntegrationAuth_aRenewedLoginMiniCantSave_saysTheNextCommandMayNeedALogin(t *testing.T) {
	t.Parallel()
	setup := newOAuthSetup(t, authtest.OAuthMCPServerParams{})
	setup.saveLogin(t, &oauth2.Token{AccessToken: "old", RefreshToken: "r1", Expiry: time.Now().Add(-time.Hour)})
	internal := filepath.Join(setup.cfg, "internal")
	if err := os.Chmod(internal, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(
		func() { os.Chmod(internal, 0o700) },
	) //nolint:errcheck // lets the temp dir's removal see an error instead

	_, stderr, code := runCLI(t, setup.cfg, "call", "svc", "getData", "{}")

	if code != 0 || strings.Count(stderr, "\n") != 1 ||
		!strings.HasPrefix(stderr, "mini: renewed the login for svc but couldn't save it: ") ||
		!strings.HasSuffix(stderr, ": permission denied. The next command may ask you to log in again.\n") {
		t.Errorf(
			"mini call exited %d with stderr:\n%s\nwant exit 0 and one line saying the login wasn't saved",
			code,
			stderr,
		)
	}
}

func TestIntegrationAuth_interruptEndsACommandWaitingOnATokenRefresh(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{{"call", "svc", "getData", "{}"}, {"ls", "svc"}, {"status"}, {"test"}} {
		t.Run(args[0], func(t *testing.T) {
			t.Parallel()
			setup := newOAuthSetup(t, authtest.OAuthMCPServerParams{})
			setup.saveLogin(
				t,
				&oauth2.Token{AccessToken: "old", RefreshToken: "r1", Expiry: time.Now().Add(-time.Hour)},
			)
			refreshing := holdTokenRequests(setup.tokens)
			mini := exec.Command(miniBin, cliArgs(setup.cfg, args)...)
			var stderr strings.Builder
			mini.Stderr = &stderr
			if err := mini.Start(); err != nil {
				t.Fatal(err)
			}
			exited := make(chan error, 1)
			go func() { exited <- mini.Wait() }()
			t.Cleanup(func() { mini.Process.Kill() }) //nolint:errcheck // it has exited unless the test failed first

			<-refreshing
			if err := mini.Process.Signal(os.Interrupt); err != nil {
				t.Fatal(err)
			}

			select {
			case <-exited:
			case <-time.After(3 * time.Second):
				t.Fatalf("mini %s still running 3s after Ctrl-C during a token refresh", args[0])
			}
			if strings.Contains(stderr.String(), "login") {
				t.Errorf("mini %s, interrupted, printed a login problem:\n%s", args[0], stderr.String())
			}
		})
	}
}

// holdTokenRequests holds the next token request until its client goes away, returning a channel closed
// when that request arrives.
func holdTokenRequests(tokens *authtest.TokenServer) <-chan struct{} {
	arrived := make(chan struct{})
	tokens.Mu.Lock()
	tokens.HoldReady, tokens.HoldGate, tokens.HoldCanceled = arrived, make(chan struct{}), make(chan struct{})
	tokens.Mu.Unlock()
	return arrived
}
