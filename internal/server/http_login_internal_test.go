//go:build test

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/getfusi/mini/internal/auth"
	"github.com/getfusi/mini/internal/auth/authtest"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
	"github.com/getfusi/mini/internal/testutil"
	"github.com/getfusi/mini/internal/transport"
)

type loginFixture struct {
	srv      *Server
	http     *httptest.Server
	handled  chan struct{}
	upstream *authtest.OAuthMCPServer
	sc       config.ServerConfig
}

func newLoginFixture(t *testing.T, p authtest.OAuthMCPServerParams) *loginFixture {
	t.Helper()
	srv := newInternalAuthTestServer(t)
	t.Cleanup(srv.Close)
	srv.cfg.DisableLoginBrowserOpen = true
	tokenServer := authtest.NewTokenServer(t)
	p.AuthServerURL = tokenServer.Srv.URL
	f := &loginFixture{srv: srv, handled: make(chan struct{}, 8), upstream: authtest.NewOAuthMCPServer(t, p)}
	f.sc = config.ServerConfig{Name: "svc", Transport: "http", URL: f.upstream.URL, Auth: tokenServer.AuthConfig()}
	configtest.WriteServer(t, srv.configDir, f.sc)
	f.http = testutil.Serve(t, func(w http.ResponseWriter, r *http.Request) {
		srv.ServeHTTP(w, r)
		f.handled <- struct{}{}
	})
	return f
}

type loginStream struct {
	resp  *http.Response
	lines *json.Decoder
}

func (f *loginFixture) postLogin(ctx context.Context, t *testing.T, server string) *loginStream {
	t.Helper()
	body := bytes.NewReader([]byte(`{"server":"` + server + `"}`))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, f.http.URL+"/login", body)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := f.http.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() }) //nolint:errcheck // releases the stream; the test already read it
	return &loginStream{resp: resp, lines: json.NewDecoder(resp.Body)}
}

func (s *loginStream) next(t *testing.T) map[string]any {
	t.Helper()
	var line map[string]any
	if err := s.lines.Decode(&line); err != nil {
		t.Fatalf("read login line: %v", err)
	}
	return line
}

func (s *loginStream) authURL(t *testing.T) string {
	t.Helper()
	line := s.next(t)
	authURL, _ := line["url"].(string)
	if authURL == "" {
		t.Fatalf("first login line = %v, want the authorization URL", line)
	}
	return authURL
}

func denyAuthorization(t *testing.T, authURL string) {
	t.Helper()
	callback := authtest.LoopbackRedirectURI(t, authURL)
	parsed, err := url.Parse(authURL)
	if err != nil {
		t.Fatal(err)
	}
	callback.RawQuery = url.Values{"error": {"access_denied"}, "state": {parsed.Query().Get("state")}}.Encode()
	if resp, err := http.Get(callback.String()); err == nil {
		resp.Body.Close() //nolint:errcheck // the denial is read from the login outcome, not this page
	}
}

func TestServeLogin_urlLineComesFirstAndOutcomeFollowsTheReconnect(t *testing.T) {
	f := newLoginFixture(t, authtest.OAuthMCPServerParams{BlockConnecting: true})
	stream := f.postLogin(t.Context(), t, "svc")
	authURL := stream.authURL(t)
	if got := stream.resp.Header.Get("Content-Type"); got != "application/x-ndjson" {
		t.Errorf("Content-Type = %q, want application/x-ndjson", got)
	}
	login := authFlow(f.srv, "svc")

	authtest.CompleteAuthorization(t, authURL, "test-auth-code")
	testutil.WaitForReceive(t, f.upstream.Connecting, "the reconnect to reach the upstream")
	select {
	case <-login.done:
		t.Fatal("the login had an outcome while its reconnect was still blocked")
	default:
	}
	f.upstream.UnblockConnecting()

	line := stream.next(t)
	if line["ok"] != true || line["expires"] == nil || line["connect_error"] != nil {
		t.Errorf("outcome = %v, want ok with an expiry and no connect error", line)
	}
	if !f.srv.isUpstreamConnected("svc") {
		t.Error("svc isn't connected when the outcome arrives")
	}
}

func TestServeLogin_leavesTheBrowserClosedWhereTheLoginActionOpensIt(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix-only: the browser command uses shell redirection")
	}
	f := newLoginFixture(t, authtest.OAuthMCPServerParams{})
	f.srv.cfg.DisableLoginBrowserOpen = false
	opened := filepath.Join(t.TempDir(), "opened")
	f.sc.Auth.BrowserCmd = `printf '%s\n' >> ` + opened
	configtest.WriteServer(t, f.srv.configDir, f.sc)

	f.postLogin(t.Context(), t, "svc").authURL(t)
	if _, err := os.Stat(auth.LaunchDir(f.srv.configDir)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("mini wrote a page for the browser to open (stat = %v), want that left to mini login", err)
	}
	started, err := configureLoginAction(t.Context(), f.srv)
	if err != nil {
		t.Fatal(err)
	}

	agentURL, _ := started.(map[string]any)["url"].(string)
	got := strings.Split(strings.TrimSuffix(waitForOpenedURLs(t, opened), "\n"), "\n")
	if len(got) != 1 || authtest.LaunchedURL(t, got[0]) != agentURL {
		t.Errorf("browser opened %q, want only a launcher for login action's URL %q", got, agentURL)
	}
}

func waitForOpenedURLs(t *testing.T, path string) string {
	t.Helper()
	for range 100 {
		data, err := os.ReadFile(path) //fileiolint:allow output of the browser process
		if err == nil && len(data) > 0 {
			return string(data)
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("the browser command never ran")
	return ""
}

func TestServeLogin_deniedLoginSaysWhatThePageSays(t *testing.T) {
	f := newLoginFixture(t, authtest.OAuthMCPServerParams{})
	stream := f.postLogin(t.Context(), t, "svc")

	denyAuthorization(t, stream.authURL(t))

	line := stream.next(t)
	want := "Access was denied, so svc isn't connected to mini.\nTo log in again, run:\n  mini login svc"
	if line["error"] == nil || line["message"] != want {
		t.Errorf("outcome = %v, want an error saying %q", line, want)
	}
}

func TestServeLogin_failedSaveIsASaveLoginError(t *testing.T) {
	f := newLoginFixture(t, authtest.OAuthMCPServerParams{})
	stream := f.postLogin(t.Context(), t, "svc")
	authURL := stream.authURL(t)
	testutil.WriteFile(
		t,
		filepath.Join(auth.TokenPath(f.srv.configDir, "svc"), "blocked"),
		"a directory at the token's path",
	)

	authtest.CompleteAuthorization(t, authURL, "test-auth-code")

	line := stream.next(t)
	if message, _ := line["message"].(string); line["error"] == nil || !strings.HasPrefix(message, "save login: ") {
		t.Errorf("outcome = %v, want a save login error", line)
	}
}

func TestServeLogin_aRunningServersFailedReconnectIsOKWithItsConnectError(t *testing.T) {
	f := newLoginFixture(t, authtest.OAuthMCPServerParams{FailConnecting: true})
	f.srv.startNeverConnecting(f.sc)
	stream := f.postLogin(t.Context(), t, "svc")

	authtest.CompleteAuthorization(t, stream.authURL(t), "test-auth-code")

	line := stream.next(t)
	if connectErr, _ := line["connect_error"].(string); line["ok"] != true || connectErr == "" {
		t.Errorf("outcome = %v, want ok with the reconnect's error", line)
	}
	if line["connect_retrying"] != true {
		t.Errorf("connect_retrying = %v, want true: the server keeps retrying with the saved login",
			line["connect_retrying"])
	}
}

func TestServeLogin_endingTheRequestCancelsTheLoginAndReleasesItsPort(t *testing.T) {
	f := newLoginFixture(t, authtest.OAuthMCPServerParams{})
	ctx, cancel := context.WithCancel(t.Context())
	stream := f.postLogin(ctx, t, "svc")
	stream.authURL(t)
	flow := authFlow(f.srv, "svc")

	cancel()

	testutil.WaitForReceive(t, flow.done, "the login to end with its request")
	if !errors.Is(flow.outcome.err, errLoginRequestEnded) {
		t.Errorf("outcome = %+v, want the login cancelled by its request ending", flow.outcome)
	}
	authtest.RequireCallbackPortReleased(t, flow.login)
}

func TestServeLogin_endingTheRequestAfterTheTokenIsSavedLetsTheReconnectFinish(t *testing.T) {
	f := newLoginFixture(t, authtest.OAuthMCPServerParams{BlockConnecting: true})
	ctx, cancel := context.WithCancel(t.Context())
	stream := f.postLogin(ctx, t, "svc")
	authURL := stream.authURL(t)
	flow := authFlow(f.srv, "svc")
	authtest.CompleteAuthorization(t, authURL, "test-auth-code")
	testutil.WaitForReceive(t, f.upstream.Connecting, "the reconnect, which follows the token save")

	cancel()
	testutil.WaitForReceive(t, f.handled, "the login request to end")
	f.upstream.UnblockConnecting()

	testutil.WaitForReceive(t, flow.done, "the reconnect to finish")
	if flow.outcome.err != nil || flow.outcome.connectErr != nil || !f.srv.isUpstreamConnected("svc") {
		t.Errorf(
			"outcome = %+v, connected %v; want the reconnect to complete",
			flow.outcome,
			f.srv.isUpstreamConnected("svc"),
		)
	}
}

func TestServeLogin_loginReplacedAfterItsTokenIsSavedStillConnects(t *testing.T) {
	f := newLoginFixture(t, authtest.OAuthMCPServerParams{BlockConnecting: true})
	stream := f.postLogin(t.Context(), t, "svc")
	authtest.CompleteAuthorization(t, stream.authURL(t), "test-auth-code")
	testutil.WaitForReceive(t, f.upstream.Connecting, "the reconnect, which follows the token save")
	f.postLogin(t.Context(), t, "svc").authURL(t)

	f.upstream.UnblockConnecting()

	line := stream.next(t)
	connected := f.srv.isUpstreamConnected("svc")
	if line["ok"] != true || line["connect_error"] != nil || !connected {
		t.Errorf("outcome = %v, connected %v; want ok and svc connected", line, connected)
	}
}

func TestServeLogin_anEditDuringTheReconnect_reportsNoConnectError(t *testing.T) {
	f := newLoginFixture(t, authtest.OAuthMCPServerParams{BlockConnecting: true})
	stream := f.postLogin(t.Context(), t, "svc")
	authtest.CompleteAuthorization(t, stream.authURL(t), "test-auth-code")
	testutil.WaitForReceive(t, f.upstream.Connecting, "the reconnect, which follows the token save")

	edited := f.sc
	edited.Headers = map[string]string{"X-Edited": "1"}
	configtest.WriteServer(t, f.srv.configDir, edited)
	f.srv.applyServerFiles()
	f.upstream.UnblockConnecting()

	if line := stream.next(t); line["ok"] != true || line["connect_error"] != nil {
		t.Errorf("outcome = %v, want ok: the edit's own connect replaced the login's", line)
	}
}

func TestServeLogin_cancelledLoginReportsWhy(t *testing.T) {
	for _, tc := range []struct {
		name   string
		cancel func(t *testing.T, f *loginFixture)
		want   string
	}{
		{"another login", func(t *testing.T, f *loginFixture) {
			f.postLogin(t.Context(), t, "svc").authURL(t)
		}, "login cancelled: replaced by a newer login for this server; finish that one in its browser tab"},
		{"a settings change", func(t *testing.T, f *loginFixture) {
			edited := f.sc
			edited.Headers = map[string]string{"X-Edited": "1"}
			configtest.WriteServer(t, f.srv.configDir, edited)
			f.srv.applyServerFiles()
		}, "login cancelled: the server's settings changed; run `mini login` again to log in with them"},
		{"remove_server", func(t *testing.T, f *loginFixture) {
			if _, err := f.srv.removeServerFromAgent("svc"); err != nil {
				t.Fatal(err)
			}
		}, "login cancelled: the server was removed; add it again with `mini add` to log in"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newLoginFixture(t, authtest.OAuthMCPServerParams{})
			startLoadedServer(t, f.srv, "svc")
			stream := f.postLogin(t.Context(), t, "svc")
			stream.authURL(t)

			tc.cancel(t, f)

			if line := stream.next(t); line["message"] != tc.want {
				t.Errorf("outcome = %v, want %q", line, tc.want)
			}
		})
	}
}

func TestServeLogin_anotherServersLoginTakesOverTheCallbackPort(t *testing.T) {
	f := newLoginFixture(t, authtest.OAuthMCPServerParams{})
	listenOnConfiguredCallbackPort(t, f)
	other := f.sc
	other.Name = "other"
	configtest.WriteServer(t, f.srv.configDir, other)
	waiting := f.postLogin(t.Context(), t, "svc")
	waiting.authURL(t)

	f.postLogin(t.Context(), t, "other").authURL(t)

	want := "login cancelled: a login to other started, which needs the same port; log in again once it's done"
	if line := waiting.next(t); line["message"] != want {
		t.Errorf("svc's outcome = %v, want %q", line, want)
	}
}

func TestServeLogin_aPortHeldOutsideMiniIsReportedWithoutARetry(t *testing.T) {
	f := newLoginFixture(t, authtest.OAuthMCPServerParams{})
	port := listenOnConfiguredCallbackPort(t, f)
	held, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close() //nolint:errcheck

	line := f.postLogin(t.Context(), t, "svc").next(t)

	message, _ := line["message"].(string)
	if line["error"] != "login_failed" || !strings.Contains(message, fmt.Sprintf("port %d", port)) ||
		!strings.Contains(message, "another app") {
		t.Errorf("login with the port held elsewhere = %v, want the port-taken error", line)
	}
}

// listenOnConfiguredCallbackPort makes logins listen on the port svc's file names, as they do outside tests.
func listenOnConfiguredCallbackPort(t *testing.T, f *loginFixture) int {
	t.Helper()
	f.sc.Auth = authConfigWithFreeCallbackPort(t, f.sc.Auth)
	configtest.WriteServer(t, f.srv.configDir, f.sc)
	auth.UseCallbackListenAddr(fmt.Sprintf("127.0.0.1:%d", f.sc.Auth.CallbackPort))
	t.Cleanup(auth.UseEphemeralCallbackPort)
	return f.sc.Auth.CallbackPort
}

func TestServeLogin_reloadMatchingTheLoginsSettingsDoesNotCancelIt(t *testing.T) {
	f := newLoginFixture(t, authtest.OAuthMCPServerParams{})
	before := f.sc
	before.Headers = map[string]string{"X-Before-Probe": "1"}
	f.srv.startNeverConnecting(before)
	stream := f.postLogin(t.Context(), t, "svc")
	authURL := stream.authURL(t)

	f.srv.applyServerFiles()
	authtest.CompleteAuthorization(t, authURL, "test-auth-code")

	if line := stream.next(t); line["ok"] != true {
		t.Errorf("outcome = %v, want the login to finish despite the reload", line)
	}
}

func startLoadedServer(t *testing.T, srv *Server, name string) {
	t.Helper()
	sc, found, err := config.LookupServer(srv.configDir, name)
	if err != nil || !found {
		t.Fatalf("load %s: found=%v err=%v", name, found, err)
	}
	srv.startNeverConnecting(sc)
}

func TestRetriesAfter(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{name: "a failure a retry can fix", err: errors.New("initialize: 503 Service Unavailable"), want: true},
		{name: "the server refuses the new login", err: fmt.Errorf("svc: %w", transport.ErrReauthRequired)},
		{name: "a missing environment variable", err: &config.UnsetEnvError{Names: []string{"TOKEN"}}},
		{name: "mini shutting down", err: fmt.Errorf("server %q: %w", "svc", errClosed)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := retriesAfter(tc.err); got != tc.want {
				t.Errorf("retriesAfter(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

func TestServeLogin_aLoginThatAppliesAnEditTellsAgentsBeforeTheURLLine(t *testing.T) {
	f := newLoginFixture(t, authtest.OAuthMCPServerParams{})
	before := f.sc
	before.Headers = map[string]string{"X-Before-Edit": "1"}
	startListing(f.srv, before, "ping")
	stream := readyAgentStream(f.srv)

	f.postLogin(t.Context(), t, "svc").authURL(t)

	if got := receiveCount(stream); got != 1 {
		t.Errorf("a login that replaced svc and its listed tools sent %d tools/list_changed, want 1", got)
	}
}
