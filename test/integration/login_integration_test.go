//go:build integration

package integration_test

import (
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"

	"golang.org/x/oauth2"

	"github.com/getfusi/mini/internal/auth/authtest"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
)

const (
	firstTestPort = 20000
	// A released ":0" port goes back to the ephemeral range, where another test can take it before mini binds it.
	linuxEphemeralPortStart = 32768
	testPortCount           = linuxEphemeralPortStart - firstTestPort
)

var lastTestPort = func() *atomic.Int64 {
	var last atomic.Int64
	last.Store(int64(os.Getpid()))
	return &last
}()

func freeLoopbackPort(t *testing.T) int {
	t.Helper()
	for range testPortCount {
		port := firstTestPort + int(lastTestPort.Add(1)%testPortCount)
		if portFreeOnBothLoopbacks(port) {
			return port
		}
	}
	t.Fatalf("no free loopback port from %d to %d", firstTestPort, firstTestPort+testPortCount-1)
	return 0
}

func portFreeOnBothLoopbacks(port int) bool {
	for _, host := range []string{"127.0.0.1", "::1"} {
		listener, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(port)))
		if errors.Is(err, syscall.EADDRINUSE) {
			return false
		}
		if err == nil {
			listener.Close()
		}
	}
	return true
}

func TestIntegrationLogin_miniLoginLogsInThroughTheRunningDaemon(t *testing.T) {
	t.Parallel()
	cfg := oauthServerConfig(t)
	startHealthyDaemon(t, cfg)

	run, err := runMiniLogin(t, cfg)

	if err != nil || !strings.HasPrefix(run.authorized, "logged in to svc (expires ") {
		t.Fatalf("mini login = %v, printed %q; want it authorized", err, run.authorized)
	}
	if tools := connect(t, cfg).listTools(); !strings.Contains(tools, "svc__getData") {
		t.Errorf("tools/list right after mini login = %s, want svc's getData", tools)
	}
}

func TestIntegrationLogin_aLoginThroughTheDaemonOpensTheConfigPageOnTheServersTools(t *testing.T) {
	t.Parallel()
	cfg := oauthServerConfig(t)
	startHealthyDaemon(t, cfg)

	run, err := runMiniLogin(t, cfg)
	if err != nil || run.nextPage == "" {
		t.Fatalf("mini login = %v, sent the browser to %q; want the config page", err, run.nextPage)
	}
	page := openConfigPage(t, run.nextPage)
	page.startSession()

	if tools := page.waitForTools(); !slices.Contains(tools, "getData") {
		t.Errorf("the config page lists svc's tools as %v, want getData among them", tools)
	}
}

func TestIntegrationLogin_theConfigPageLinkSaysALoginOpenedIt(t *testing.T) {
	t.Parallel()
	cfg := oauthServerConfig(t)
	startHealthyDaemon(t, cfg)

	run, err := runMiniLogin(t, cfg)

	if got := loginFlag(t, run.nextPage); err != nil || got != "1" {
		t.Errorf("mini login = %v, sent the browser to a page with login=%q; want login=1", err, got)
	}
}

func loginFlag(t *testing.T, link string) string {
	t.Helper()
	parsed, err := url.Parse(link)
	if err != nil {
		t.Fatalf("config page link %q: %v", link, err)
	}
	fragment, err := url.ParseQuery(parsed.Fragment)
	if err != nil {
		t.Fatalf("config page link %q: fragment: %v", link, err)
	}
	return fragment.Get("login")
}

func TestIntegrationLogin_miniLoginWithoutADaemonStartsOneAndOpensTheServersTools(t *testing.T) {
	t.Parallel()
	cfg := oauthServerConfig(t)

	run, err := runMiniLogin(t, cfg)

	if err != nil || !strings.HasPrefix(run.authorized, "logged in to svc (expires ") {
		t.Fatalf("mini login = %v, printed %q; want it authorized", err, run.authorized)
	}
	if run.callbackStatus != http.StatusSeeOther || !pageURL.MatchString(run.nextPage) {
		t.Fatalf(
			"the sign-in callback answered %d to %q; want a 303 to the config page",
			run.callbackStatus,
			run.nextPage,
		)
	}
	page := openConfigPage(t, run.nextPage)
	page.startSession()
	if tools := page.waitForTools(); !slices.Contains(tools, "getData") {
		t.Errorf("the config page lists svc's tools as %v, want getData among them", tools)
	}
}

func TestIntegrationLogin_miniLoginToAServerThatCantConnectYet_saysMiniKeepsRetrying(t *testing.T) {
	t.Parallel()
	cfg := oauthServerConfigFor(t, authtest.OAuthMCPServerParams{FailConnecting: true})
	startHealthyDaemon(t, cfg)

	run, err := runMiniLogin(t, cfg)

	want := "mini couldn't connect to svc yet"
	if err != nil || len(run.after) < 1 || !strings.HasPrefix(run.after[0], want) ||
		!strings.Contains(run.after[0], "`mini status`") {
		t.Errorf("mini login = %v, printed %q then %q; want the login saved, then %q naming mini status",
			err, run.authorized, run.after, want)
	}
}

func TestIntegrationLogin_aLoginTheProviderRevoked_showsInMiniStatusAsNeedingMiniLogin(t *testing.T) {
	t.Parallel()
	setup := newOAuthSetup(t, authtest.OAuthMCPServerParams{})
	startHealthyDaemon(t, setup.cfg)
	if _, err := runMiniLogin(t, setup.cfg); err != nil {
		t.Fatalf("mini login: %v", err)
	}
	agent := connect(t, setup.cfg)
	if result := agent.execResult("svc", "getData", nil); result.IsError {
		t.Fatalf("svc__getData before the revocation failed: %s", result.Text)
	}

	setup.upstream.Revoke()
	setup.tokens.RespondWith(http.StatusBadRequest, `{"error":"invalid_grant"}`)
	if result := agent.execResult("svc", "getData", nil); !result.IsError ||
		!strings.Contains(result.Text, "mini login svc") {
		t.Fatalf("svc__getData after the revocation = %+v, want an error naming mini login svc", result)
	}
	stdout, _, code := runCLI(t, setup.cfg, "status")

	if code == 0 || !strings.Contains(statusLine(stdout, "svc"), "needs a login; run `mini login svc`") {
		t.Errorf(
			"mini status exited %d with:\n%s\nwant svc's row to say needs a login; run `mini login svc`",
			code,
			stdout,
		)
	}
}

func TestIntegrationLogin_aLoginTheProviderRevoked_showsOnTheConfigPageBesideTheTools(t *testing.T) {
	t.Parallel()
	setup := newOAuthSetup(t, authtest.OAuthMCPServerParams{})
	startHealthyDaemon(t, setup.cfg)
	if _, err := runMiniLogin(t, setup.cfg); err != nil {
		t.Fatalf("mini login: %v", err)
	}
	setup.upstream.Revoke()
	setup.tokens.RespondWith(http.StatusBadRequest, `{"error":"invalid_grant"}`)
	if result := connect(t, setup.cfg).execResult("svc", "getData", nil); !result.IsError {
		t.Fatalf("svc__getData after the revocation = %+v, want an error", result)
	}
	out, _, _ := runCLI(t, setup.cfg, "config", "svc")
	page := openConfigPage(t, pageURL.FindString(out))
	page.startSession()

	var view struct {
		State        string
		LoginRevoked bool `json:"login_revoked"`
		Tools        []struct{ Name string }
	}
	status := page.do(pageRequest{method: http.MethodGet, path: "/api/server"}, &view)
	if status != http.StatusOK || view.State != "ready" || !view.LoginRevoked || len(view.Tools) == 0 {
		t.Errorf("the page's view of svc = %d %+v; want it ready with its tools, marked login_revoked", status, view)
	}
}

func statusLine(table, server string) string {
	for line := range strings.Lines(table) {
		if strings.HasPrefix(line, server+" ") {
			return line
		}
	}
	return ""
}

func oauthServerConfig(t *testing.T) string {
	t.Helper()
	return oauthServerConfigFor(t, authtest.OAuthMCPServerParams{})
}

func oauthServerConfigFor(t *testing.T, upstream authtest.OAuthMCPServerParams) string {
	t.Helper()
	return newOAuthSetup(t, upstream).cfg
}

type oauthSetup struct {
	cfg      string
	tokens   *authtest.TokenServer
	upstream *authtest.OAuthMCPServer
}

func newOAuthSetup(t *testing.T, upstream authtest.OAuthMCPServerParams) oauthSetup {
	t.Helper()
	tokenServer := authtest.NewTokenServer(t)
	upstream.AuthServerURL = tokenServer.Srv.URL
	cfg := shortConfigDir(t)
	settings := config.DefaultConfig()
	settings.DisableLoginBrowserOpen = true
	configtest.WriteConfig(t, cfg, settings)
	oauth := tokenServer.AuthConfig()
	oauth.CallbackPort = freeLoopbackPort(t)
	server := authtest.NewOAuthMCPServer(t, upstream)
	configtest.WriteServer(t, cfg, config.ServerConfig{Name: "svc", Transport: "http", URL: server.URL, Auth: oauth})
	return oauthSetup{cfg: cfg, tokens: tokenServer, upstream: server}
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

type miniLoginRun struct {
	authURL        string
	authorized     string
	after          []string
	callbackStatus int
	nextPage       string
}

func runMiniLogin(t *testing.T, cfg string) (miniLoginRun, error) {
	t.Helper()
	mini := startMini(t, cfg, "login", "svc")
	var run miniLoginRun
	run.authURL = mini.waitForLine(t, "http")
	if resp := authtest.Authorize(t, run.authURL, "test-auth-code"); resp != nil {
		resp.Body.Close()
		run.callbackStatus = resp.StatusCode
		run.nextPage = resp.Header.Get("Location")
	}
	run.authorized = mini.waitForLine(t, "logged in to")
	for line := range mini.lines { // Wait closes the pipe, so the output is read to its end first
		run.after = append(run.after, line)
	}
	return run, mini.exited()
}
