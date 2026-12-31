//go:build integration && !windows

package tui

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/getfusi/mini/internal/auth/authtest"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
	"github.com/getfusi/mini/internal/fileio"
	"github.com/getfusi/mini/internal/testutil"
)

// One test covers both, since each run starts a daemon, and the macOS runner's timing tests feel the load.
func TestIntegrationInitUI_aLoginSendsTheBrowserToTheServersToolsAndOutlivesAQuit(t *testing.T) {
	login := signInDuringInit(t, authtest.OAuthMCPServerParams{})

	page, err := url.Parse(login.next)
	if err != nil || !strings.HasPrefix(login.next, "http://127.0.0.1:") ||
		!strings.Contains(page.Fragment, "login=1") {
		t.Fatalf("the sign-in sent the browser to %q, want svc's page in mini, greeting the login", login.next)
	}
	if tools := pageTools(t, page); !slices.Contains(tools, "getData") {
		t.Errorf("svc's page lists the tools %v, want getData", tools)
	}
	login.term.waitFor("svc  ✓ logged in")
	login.term.press("ctrl+c")
	login.term.waitFor("kept svc, which you logged in to")
	if code := login.term.exitCode(); code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
	if !configtest.ServerSaved(t, login.configDir, "svc") {
		t.Error("svc isn't in mini after quitting, want the server signed in to kept")
	}
}

func TestIntegrationInitUI_aSetupThatWentFinePointsToNoLogFile(t *testing.T) {
	login := signInDuringInit(t, authtest.OAuthMCPServerParams{})
	login.term.waitFor("svc  ✓ logged in")
	output := finishInit(login.term, "Claude Code: Removing svc")

	if strings.Contains(output, "init.log") {
		t.Errorf("init's output points to a log file after a setup that went fine:\n%s", output)
	}
	if _, err := os.Stat(filepath.Join(login.configDir, "internal", "init.log")); !os.IsNotExist(err) {
		t.Errorf("init.log: %v, want none written", err)
	}
}

func TestIntegrationInitUI_aWarningDuringSetupPointsToTheLogFile(t *testing.T) {
	login := signInDuringInit(t, authtest.OAuthMCPServerParams{FailConnecting: true})
	login.term.waitFor("svc  ✓ logged in")
	output := finishInit(login.term, "> Just connect mini")

	logFile := filepath.Join(login.configDir, "internal", "init.log")
	if !strings.Contains(strings.ReplaceAll(output, "\n", ""), "warnings from setup are in "+logFile) {
		t.Errorf("init's output doesn't point to %s:\n%s", logFile, output)
	}
	if logged := string(testutil.ReadFile(t, logFile)); !strings.Contains(logged, "couldn't connect to svc") {
		t.Errorf("init.log = %q, want the failed connect after the login", logged)
	}
}

func finishInit(term *terminal, settled string) string {
	term.press("tab", "enter")
	term.waitFor("Connect mini to Claude Code")
	term.waitFor(settled) // Connect ignores enter on its first choice until its checks finish.
	term.press("enter")
	if code := term.exitCode(); code != 0 {
		term.t.Fatalf("exit code = %d, want 0; screen:\n%s", code, term.text())
	}
	return term.text()
}

type initLogin struct {
	term      *terminal
	configDir string
	// next is where the sign-in sent the browser.
	next string
}

func signInDuringInit(t *testing.T, upstreamParams authtest.OAuthMCPServerParams) initLogin {
	t.Helper()
	tokens := authtest.NewTokenServer(t)
	upstreamParams.AuthServerURL = tokens.Srv.URL
	upstream := authtest.NewOAuthMCPServer(t, upstreamParams)
	gate := newGatedProxy(t, upstream.URL)
	configDir := shortConfigDir(t)
	opened := filepath.Join(t.TempDir(), "opened")
	settings := config.DefaultConfig()
	settings.BrowserCommand = "echo >> " + opened
	configtest.WriteConfig(t, configDir, settings)
	home := t.TempDir()
	testutil.WriteFile(t, filepath.Join(home, ".claude.json"),
		`{"mcpServers":{"svc":{"type":"http","url":"`+gate.URL+`"}}}`)
	term := startTerminal(t, terminalParams{home: home, configDir: configDir, args: []string{"init"}})
	t.Cleanup(func() { stopDaemon(configDir) })

	term.waitFor("[x] svc")
	term.press("tab", "enter")
	term.waitFor("Which popular servers would you like to add?")
	term.press("tab", "enter")
	giveStagedServerTheTokenServersApp(t, configDir, tokens)
	gate.open()
	term.waitFor("press enter to log in")
	term.press("enter")
	return initLogin{term: term, configDir: configDir, next: authorizeIn(t, opened)}
}

// The import carries no OAuth app, and the test's token server lets none register, so the staged
// server gets the token server's before init checks it.
func giveStagedServerTheTokenServersApp(t *testing.T, configDir string, tokens *authtest.TokenServer) {
	t.Helper()
	pattern := filepath.Join(configDir, "internal", "init-stage-*", "servers", "svc.yaml")
	deadline := time.Now().Add(10 * time.Second)
	for {
		if staged, _ := filepath.Glob(pattern); len(staged) == 1 {
			stageDir := filepath.Dir(filepath.Dir(staged[0]))
			sc, err := config.ReadUnexpandedServer(stageDir, "svc")
			if err != nil {
				t.Fatal(err)
			}
			sc.Auth = tokens.AuthConfig()
			sc.Auth.CallbackPort = freeLoopbackPort(t)
			replaceStagedServer(t, staged[0], sc)
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("no staged svc matching %s after 10s", pattern)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func replaceStagedServer(t *testing.T, path string, sc config.ServerConfig) {
	t.Helper()
	data, err := config.EncodeServerFile(sc)
	if err != nil {
		t.Fatal(err)
	}
	// init may be loading the file, and skips the login when it reads a half-written one.
	if err := fileio.ReplaceFile(path, data, fileio.ReplaceOptions{Perm: 0o600}); err != nil {
		t.Fatal(err)
	}
}

// authorizeIn approves the login whose launcher the browser command recorded in opened, and returns
// where the sign-in sent the browser next.
func authorizeIn(t *testing.T, opened string) string {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		data, err := os.ReadFile(opened) //fileiolint:allow polling for the file the browser command writes
		if err == nil && strings.TrimSpace(string(data)) != "" {
			authURL := authtest.LaunchedURL(t, strings.TrimSpace(string(data)))
			resp := authtest.Authorize(t, authURL, "test-auth-code")
			if resp == nil {
				t.Fatal("the sign-in callback closed without an answer")
			}
			resp.Body.Close()
			return resp.Header.Get("Location")
		}
		if time.Now().After(deadline) {
			t.Fatal("init opened no browser within 30s")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func pageTools(t *testing.T, page *url.URL) []string {
	t.Helper()
	origin := "http://" + page.Host
	fragment, err := url.ParseQuery(page.Fragment)
	if err != nil {
		t.Fatal(err)
	}
	var session struct{ Bearer string }
	if status := pageCall(t, pageRequest{
		url: origin + "/api/session", method: http.MethodPost, body: `{"entry":"` + fragment.Get("t") + `"}`,
	}, &session); status != http.StatusOK {
		t.Fatalf("POST /api/session = %d, want a session", status)
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		var view struct {
			State string
			Tools []struct{ Name string }
		}
		status := pageCall(
			t,
			pageRequest{url: origin + "/api/server", method: http.MethodGet, bearer: session.Bearer},
			&view,
		)
		if status == http.StatusOK && view.State == "ready" {
			var names []string
			for _, tool := range view.Tools {
				names = append(names, tool.Name)
			}
			return names
		}
		if time.Now().After(deadline) {
			t.Fatalf("GET /api/server = %d %s after 30s, want ready", status, view.State)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

type pageRequest struct{ url, method, body, bearer string }

func pageCall(t *testing.T, r pageRequest, into any) int {
	t.Helper()
	req, err := http.NewRequest(r.method, r.url, strings.NewReader(r.body))
	if err != nil {
		t.Fatal(err)
	}
	parsed, _ := url.Parse(r.url) //nolint:errcheck // NewRequest just parsed it
	req.Header.Set("Origin", "http://"+parsed.Host)
	req.Header.Set("Content-Type", "application/json")
	if r.bearer != "" {
		req.Header.Set("Authorization", "Bearer "+r.bearer)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(into); err != nil {
		t.Fatalf("%s %s: decode: %v", r.method, r.url, err)
	}
	return resp.StatusCode
}

type gatedProxy struct {
	URL  string
	open func()
}

// newGatedProxy holds every request until open, so init checks the server only once the test set it up.
func newGatedProxy(t *testing.T, target string) gatedProxy {
	t.Helper()
	upstream, err := url.Parse(target)
	if err != nil {
		t.Fatal(err)
	}
	opened := make(chan struct{})
	proxy := httputil.NewSingleHostReverseProxy(upstream)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-opened
		proxy.ServeHTTP(w, r)
	}))
	release := sync.OnceFunc(func() { close(opened) })
	t.Cleanup(func() { release(); srv.Close() })
	return gatedProxy{URL: srv.URL, open: release}
}

// The daemon's socket lives in the config dir, and a long temp path doesn't fit a socket's.
func shortConfigDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "mini")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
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

func stopDaemon(configDir string) {
	stop := exec.Command(os.Getenv("MINI_BIN"), "--config", configDir, "daemon", "stop")
	stop.Run() //nolint:errcheck // nothing to stop when the login never started one
}
