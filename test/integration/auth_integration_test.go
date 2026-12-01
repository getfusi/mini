//go:build integration

package integration_test

import (
	"bufio"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/getfusi/mini/internal/auth/authtest"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
)

func TestIntegrationAuth_bearerTokenSentToUpstream(t *testing.T) {
	t.Parallel()
	f := newFakeHTTPMCP(t, nil)
	cfg := t.TempDir()
	configtest.WriteServer(t, cfg, config.ServerConfig{
		Name:      "svc",
		Transport: "sse",
		URL:       f.srv.URL,
		Auth: &config.AuthConfig{
			Type:  "bearer",
			Token: "my-secret-token",
		},
	})

	client := startServer(t, cfg)
	client.execTool("svc", "get_item", nil)

	if got := f.srv.Last("tools/call").Header.Get("Authorization"); got != "Bearer my-secret-token" {
		t.Errorf("expected Bearer my-secret-token, got %q", got)
	}
}

func TestIntegrationAuth_apiKeySentToUpstream(t *testing.T) {
	t.Parallel()
	f := newFakeHTTPMCP(t, nil)
	cfg := t.TempDir()
	configtest.WriteServer(t, cfg, config.ServerConfig{
		Name:      "svc",
		Transport: "sse",
		URL:       f.srv.URL,
		Auth: &config.AuthConfig{
			Type:   "apikey",
			Token:  "my-api-key",
			Header: "X-Api-Key",
		},
	})

	client := startServer(t, cfg)
	client.execTool("svc", "get_item", nil)

	if got := f.srv.Last("tools/call").Header.Get("X-Api-Key"); got != "my-api-key" {
		t.Errorf("expected my-api-key, got %q", got)
	}
}

func TestIntegrationAuth_staticHeaderForwarded(t *testing.T) {
	t.Parallel()
	f := newFakeHTTPMCP(t, nil)
	cfg := t.TempDir()
	configtest.WriteServer(t, cfg, config.ServerConfig{
		Name:      "svc",
		Transport: "sse",
		URL:       f.srv.URL,
		Headers:   map[string]string{"X-Custom-Key": "custom-value"},
	})

	client := startServer(t, cfg)
	client.execTool("svc", "get_item", nil)

	if got := f.srv.Last("tools/call").Header.Get("X-Custom-Key"); got != "custom-value" {
		t.Errorf("expected custom-value, got %q", got)
	}
}

func TestIntegrationAuth_noTokenNoAuthHeader(t *testing.T) {
	t.Parallel()
	f := newFakeHTTPMCP(t, nil)
	cfg := t.TempDir()
	configtest.WriteServer(t, cfg, config.ServerConfig{Name: "svc", Transport: "sse", URL: f.srv.URL})

	client := startServer(t, cfg)
	client.execTool("svc", "get_item", nil)

	call := f.srv.Last("tools/call")
	if call.Method == "" {
		t.Fatal("the upstream never received tools/call")
	}
	if got := call.Header.Get("Authorization"); got != "" {
		t.Errorf("expected no Authorization header without auth config, got %q", got)
	}
}

func freeLoopbackPort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port
}

func waitForLine(t *testing.T, lines <-chan string, prefix string) string {
	t.Helper()
	timeout := time.After(30 * time.Second)
	for {
		select {
		case line, open := <-lines:
			if !open {
				t.Fatalf("output ended before a line starting %q", prefix)
			}
			if strings.HasPrefix(line, prefix) {
				return line
			}
		case <-timeout:
			t.Fatalf("no output line starting %q within 30s", prefix)
		}
	}
}

func TestIntegrationAuth_miniAuthLogsInThroughTheRunningDaemon(t *testing.T) {
	t.Parallel()
	cfg := oauthServerConfig(t)
	startHealthyDaemon(t, cfg)

	run, err := runMiniAuth(t, cfg)

	if err != nil || !strings.HasPrefix(run.authorized, "authorized svc (expires ") {
		t.Fatalf("mini auth = %v, printed %q; want it authorized", err, run.authorized)
	}
	if tools := connect(t, cfg).listTools(); !strings.Contains(tools, "svc__getData") {
		t.Errorf("tools/list right after mini auth = %s, want svc's getData", tools)
	}
}

func TestIntegrationAuth_aLoginThroughTheDaemonOpensTheConfigPageOnTheServersTools(t *testing.T) {
	t.Parallel()
	cfg := oauthServerConfig(t)
	startHealthyDaemon(t, cfg)

	run, err := runMiniAuth(t, cfg)
	if err != nil || run.nextPage == "" {
		t.Fatalf("mini auth = %v, sent the browser to %q; want the config page", err, run.nextPage)
	}
	page := openConfigPage(t, run.nextPage)
	page.startSession()

	if tools := page.waitForTools("svc"); !slices.Contains(tools, "getData") {
		t.Errorf("the config page lists svc's tools as %v, want getData among them", tools)
	}
}

func TestIntegrationAuth_theConfigPageLinkSaysASignInOpenedIt(t *testing.T) {
	t.Parallel()
	cfg := oauthServerConfig(t)
	startHealthyDaemon(t, cfg)

	run, err := runMiniAuth(t, cfg)

	if got := loginFlag(t, run.nextPage); err != nil || got != "1" {
		t.Errorf("mini auth = %v, sent the browser to a page with login=%q; want login=1", err, got)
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

func TestIntegrationAuth_miniAuthWithoutADaemonStartsOneAndOpensTheServersTools(t *testing.T) {
	t.Parallel()
	cfg := oauthServerConfig(t)

	run, err := runMiniAuth(t, cfg)

	if err != nil || !strings.HasPrefix(run.authorized, "authorized svc (expires ") {
		t.Fatalf("mini auth = %v, printed %q; want it authorized", err, run.authorized)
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
	if tools := page.waitForTools("svc"); !slices.Contains(tools, "getData") {
		t.Errorf("the config page lists svc's tools as %v, want getData among them", tools)
	}
}

func TestIntegrationAuth_miniAuthToAServerThatCantConnectYet_saysMiniKeepsRetrying(t *testing.T) {
	t.Parallel()
	cfg := oauthServerConfigFor(t, authtest.OAuthMCPServerParams{FailConnecting: true})
	startHealthyDaemon(t, cfg)

	run, err := runMiniAuth(t, cfg)

	want := "mini couldn't connect to svc yet"
	if err != nil || len(run.after) < 1 || !strings.HasPrefix(run.after[0], want) ||
		!strings.Contains(run.after[0], "`mini status`") {
		t.Errorf("mini auth = %v, printed %q then %q; want the login saved, then %q naming mini status",
			err, run.authorized, run.after, want)
	}
}

func TestIntegrationAuth_aLoginTheProviderRevoked_showsInMiniStatusAsNeedingMiniAuth(t *testing.T) {
	t.Parallel()
	setup := newOAuthSetup(t, authtest.OAuthMCPServerParams{})
	startHealthyDaemon(t, setup.cfg)
	if _, err := runMiniAuth(t, setup.cfg); err != nil {
		t.Fatalf("mini auth: %v", err)
	}
	agent := connect(t, setup.cfg)
	if result := agent.execResult("svc", "getData", nil); result.IsError {
		t.Fatalf("svc__getData before the revocation failed: %s", result.Text)
	}

	setup.upstream.Revoke()
	setup.tokens.RespondWith(http.StatusBadRequest, `{"error":"invalid_grant"}`)
	if result := agent.execResult("svc", "getData", nil); !result.IsError ||
		!strings.Contains(result.Text, "mini auth svc") {
		t.Fatalf("svc__getData after the revocation = %+v, want an error naming mini auth svc", result)
	}
	stdout, _, code := runCLI(t, setup.cfg, "status")

	if code == 0 || !strings.Contains(statusLine(stdout, "svc"), "needs a login; run `mini auth svc`") {
		t.Errorf(
			"mini status exited %d with:\n%s\nwant svc's row to say needs a login; run `mini auth svc`",
			code,
			stdout,
		)
	}
}

func TestIntegrationAuth_aLoginTheProviderRevoked_showsOnTheConfigPageBesideTheTools(t *testing.T) {
	t.Parallel()
	setup := newOAuthSetup(t, authtest.OAuthMCPServerParams{})
	startHealthyDaemon(t, setup.cfg)
	if _, err := runMiniAuth(t, setup.cfg); err != nil {
		t.Fatalf("mini auth: %v", err)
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
	status := page.do(pageRequest{method: http.MethodGet, path: "/api/server?server=svc"}, &view)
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
	settings.DisableAuthBrowserOpen = true
	configtest.WriteConfig(t, cfg, settings)
	oauth := tokenServer.AuthConfig()
	oauth.CallbackPort = freeLoopbackPort(t)
	server := authtest.NewOAuthMCPServer(t, upstream)
	configtest.WriteServer(t, cfg, config.ServerConfig{Name: "svc", Transport: "http", URL: server.URL, Auth: oauth})
	return oauthSetup{cfg: cfg, tokens: tokenServer, upstream: server}
}

type miniAuthRun struct {
	authURL        string
	authorized     string
	after          []string
	callbackStatus int
	nextPage       string
}

func runMiniAuth(t *testing.T, cfg string) (miniAuthRun, error) {
	t.Helper()
	cmd := exec.Command(miniBin, "--config", cfg, "auth", "svc")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cmd.Process.Kill() //nolint:errcheck // it has exited unless the test failed first
		reapDaemons(cfg)
	})
	lines := make(chan string, 16)
	go func() {
		defer close(lines)
		for scanner := bufio.NewScanner(stdout); scanner.Scan(); {
			lines <- scanner.Text()
		}
	}()
	var run miniAuthRun
	run.authURL = waitForLine(t, lines, "http")
	if resp := authtest.Authorize(t, run.authURL, "test-auth-code"); resp != nil {
		resp.Body.Close()
		run.callbackStatus = resp.StatusCode
		run.nextPage = resp.Header.Get("Location")
	}
	run.authorized = waitForLine(t, lines, "authorized")
	for line := range lines { // Wait closes the pipe, so the output is read to its end first
		run.after = append(run.after, line)
	}
	return run, cmd.Wait()
}

type configPage struct {
	t      *testing.T
	origin string
	entry  string
	bearer string
}

func openConfigPage(t *testing.T, link string) *configPage {
	t.Helper()
	parsed, err := url.Parse(link)
	if err != nil {
		t.Fatalf("config page link %q: %v", link, err)
	}
	fragment, err := url.ParseQuery(parsed.Fragment)
	if err != nil {
		t.Fatalf("config page link %q: fragment: %v", link, err)
	}
	return &configPage{t: t, origin: "http://" + parsed.Host, entry: fragment.Get("t")}
}

func (p *configPage) startSession() {
	p.t.Helper()
	var session struct{ Bearer string }
	body := `{"entry":"` + p.entry + `"}` // the entry token is base64url, so it needs no escaping
	if status := p.do(
		pageRequest{method: http.MethodPost, path: "/api/session", body: body},
		&session,
	); status != http.StatusOK {
		p.t.Fatalf("POST /api/session = %d, want a session", status)
	}
	p.bearer = session.Bearer
}

// waitForTools polls, as the page does, since the server reconnects after the login.
func (p *configPage) waitForTools(server string) []string {
	p.t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		var view struct {
			State string
			Tools []struct{ Name string }
		}
		status := p.do(pageRequest{method: http.MethodGet, path: "/api/server?server=" + server}, &view)
		if status == http.StatusOK && view.State == "ready" {
			names := make([]string, 0, len(view.Tools))
			for _, tool := range view.Tools {
				names = append(names, tool.Name)
			}
			return names
		}
		if time.Now().After(deadline) {
			p.t.Fatalf("GET /api/server = %d %s after 30s, want ready", status, view.State)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

type pageRequest struct{ method, path, body string }

func (p *configPage) do(r pageRequest, into any) int {
	p.t.Helper()
	req, err := http.NewRequest(r.method, p.origin+r.path, strings.NewReader(r.body))
	if err != nil {
		p.t.Fatal(err)
	}
	req.Header.Set("Origin", p.origin)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+p.bearer)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		p.t.Fatal(err)
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(into); err != nil {
		p.t.Fatalf("%s %s: decode: %v", r.method, r.path, err)
	}
	return resp.StatusCode
}
