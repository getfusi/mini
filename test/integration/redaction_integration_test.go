//go:build integration

package integration_test

import (
	"bytes"
	"cmp"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/getfusi/mini/internal/auth"
	"github.com/getfusi/mini/internal/auth/authtest"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
	"github.com/getfusi/mini/internal/configui"
	"github.com/getfusi/mini/internal/daemon"
	"github.com/getfusi/mini/internal/mcptest"
	"github.com/getfusi/mini/internal/testutil"
)

// A server URL can carry an API key in its query or a password in its userinfo, and nothing mini
// prints, logs or returns may hold either. Every error site that can show a server or OAuth URL
// belongs in this test: add its failure path here when you add the site.
const credentialSentinel = "SENTINEL7f3a"

func credentialedURL(origin, path string) string {
	return strings.Replace(origin, "http://", "http://u:pw"+credentialSentinel+"@", 1) +
		path + "?api_key=" + credentialSentinel
}

// minisOutputs collects everything a user or agent could see from one mini, so a test checks them all.
type minisOutputs struct {
	t         *testing.T
	cfg       string
	daemonOut *syncBuffer
	seen      []string
}

func (o *minisOutputs) add(where, text string) {
	o.seen = append(o.seen, where+": "+text)
}

func (o *minisOutputs) cli(args ...string) {
	o.t.Helper()
	stdout, stderr, _ := runCLI(o.t, o.cfg, args...)
	o.add("mini "+strings.Join(args, " "), stdout+stderr)
}

func (o *minisOutputs) assertNoCredentials() {
	o.t.Helper()
	data, err := os.ReadFile(daemon.LogPath(o.cfg)) //fileiolint:allow reading the daemon log under test
	if err != nil && !os.IsNotExist(err) {
		o.t.Fatal(err)
	}
	o.add("daemon log file", string(data))
	if o.daemonOut != nil {
		o.add("daemon output", o.daemonOut.String())
	}
	for _, text := range o.seen {
		source, output, _ := strings.Cut(text, ": ")
		for line := range strings.Lines(output) {
			if strings.Contains(line, credentialSentinel) {
				o.t.Errorf("a credential leaked into %s: %s", source, line)
			}
		}
	}
}

func redactionDaemon(t *testing.T, server config.ServerConfig) *minisOutputs {
	t.Helper()
	cfg := shortConfigDir(t)
	settings := config.DefaultConfig()
	settings.DisableLoginBrowserOpen = true
	configtest.WriteConfig(t, cfg, settings)
	server.Name = "svc"
	server.Transport = config.TransportHTTP
	configtest.WriteServer(t, cfg, server)
	return &minisOutputs{t: t, cfg: cfg, daemonOut: startDebugDaemon(t, cfg)}
}

func TestIntegrationRedaction_connectFailure_showsNoCredentials(t *testing.T) {
	t.Parallel()
	closed := "http://127.0.0.1:" + strconv.Itoa(freeLoopbackPort(t))
	out := redactionDaemon(t, config.ServerConfig{URL: credentialedURL(closed, "/mcp")})

	agent := connect(t, out.cfg)
	var status string
	waitFor(t, "config status to say why the server is down", func() bool {
		status = configStatus(agent)
		return strings.Contains(status, "Nothing is answering at")
	})
	out.add("config status", status)
	toolError, _ := agent.execToolAllowError("svc", "get_item", nil)
	out.add("tool_error", toolError)
	out.cli("status")
	out.cli("ls", "svc")

	if !strings.Contains(toolError, closed) {
		t.Fatalf("tool_error = %q, want it to name the server that is down", toolError)
	}
	out.assertNoCredentials()
}

func TestIntegrationRedaction_toolCallFailure_showsNoCredentials(t *testing.T) {
	t.Parallel()
	checkToolCallFailureShowsNoCredentials(t, config.SessionModeShared)
}

func TestIntegrationRedaction_perSessionToolCallFailure_showsNoCredentials(t *testing.T) {
	t.Parallel()
	checkToolCallFailureShowsNoCredentials(t, config.SessionModePerSession)
}

func checkToolCallFailureShowsNoCredentials(t *testing.T, mode config.SessionMode) {
	var dropCalls atomic.Bool
	srv := mcptest.NewHTTP(t, mcptest.Upstream{
		Tools: []mcptest.Tool{{Name: "get_item"}},
		Intercept: func(w http.ResponseWriter, r *http.Request) bool {
			return dropCalls.Load() && bodyHasMethod(r, "tools/call") && dropConnection(w)
		},
	})
	out := redactionDaemon(t, config.ServerConfig{URL: credentialedURL(srv.URL, "/mcp"), SessionMode: mode})
	waitForDaemonServersConnected(t, out.cfg)
	dropCalls.Store(true)

	agent := connect(t, out.cfg)
	toolError, _ := agent.execToolAllowError("svc", "get_item", nil)
	out.add("tool_error", toolError)
	out.add("config page call", tryToolOnConfigPage(t, out.cfg))
	out.cli("call", "svc", "get_item")
	out.add("config status", configStatus(agent))
	out.cli("status")

	if !strings.Contains(toolError, "127.0.0.1") {
		t.Fatalf("tool_error = %q, want the failed call to name the server", toolError)
	}
	out.assertNoCredentials()
}

func TestIntegrationRedaction_toolsListFailure_showsNoCredentials(t *testing.T) {
	t.Parallel()
	var dropped atomic.Bool
	srv := mcptest.NewHTTP(t, mcptest.Upstream{
		Methods: map[string]mcptest.Method{"tools/list": func(mcptest.Request) mcptest.Reply {
			return mcptest.Reply{Result: map[string]any{
				"tools":      []map[string]any{{"name": "get_item", "inputSchema": map[string]any{"type": "object"}}},
				"nextCursor": "page-2",
			}}
		}},
		Intercept: func(w http.ResponseWriter, r *http.Request) bool {
			if bodyHasMethod(r, "tools/list") && bodyContains(r, "page-2") {
				dropped.Store(true)
				return dropConnection(w)
			}
			return false
		},
	})
	out := redactionDaemon(t, config.ServerConfig{URL: credentialedURL(srv.URL, "/mcp")})

	waitFor(t, "the second tools/list page to be dropped", dropped.Load)
	out.cli("status")
	out.cli("ls", "svc")
	out.cli("call", "svc", "getData", "{}")
	out.assertNoCredentials()
}

func TestIntegrationRedaction_loginDiscoveryFailure_showsNoCredentials(t *testing.T) {
	t.Parallel()
	// Only the metadata URL that keeps the server's query fails; the bare one says there's none, so the
	// error mini shows is about the URL that carries the key.
	failures := map[string]func(http.ResponseWriter){
		"metadata server error": func(w http.ResponseWriter) { w.WriteHeader(http.StatusInternalServerError) },
		"metadata for another resource": func(w http.ResponseWriter) {
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(
				w,
				`{"resource":"http://other.example/x","authorization_servers":["http://other.example"]}`,
			) //nolint:errcheck
		},
	}
	for name, fail := range failures {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var metadataFailed atomic.Bool
			srv := mcptest.NewHTTP(t, mcptest.Upstream{
				Intercept: func(w http.ResponseWriter, r *http.Request) bool {
					switch {
					case strings.HasPrefix(r.URL.Path, "/.well-known/") && r.URL.RawQuery != "":
						metadataFailed.Store(true)
						fail(w)
					case strings.HasPrefix(r.URL.Path, "/.well-known/"):
						w.WriteHeader(http.StatusNotFound)
					default:
						w.Header().Set("WWW-Authenticate", "Bearer")
						w.WriteHeader(http.StatusUnauthorized)
					}
					return true
				},
			})
			// OAuth discovery rejects a URL with userinfo outright, so this path carries the key in its query.
			out := redactionDaemon(t, config.ServerConfig{
				URL: srv.URL + "/mcp?api_key=" + credentialSentinel,
				// Its own callback port, so parallel logins don't contend for mini's fixed one.
				Auth: &config.AuthConfig{Type: config.AuthTypeOAuth2, CallbackPort: freeLoopbackPort(t)},
			})

			out.cli("login", "svc")
			out.cli("status")

			if !metadataFailed.Load() {
				t.Fatal(
					"mini never asked for the metadata URL with the server's query, so discovery never failed there",
				)
			}
			out.assertNoCredentials()
		})
	}
}

func TestIntegrationRedaction_addServerTurnedAway_showsNoCredentials(t *testing.T) {
	t.Parallel()
	srv := mcptest.NewHTTP(t, mcptest.Upstream{Authorize: func(mcptest.Request) bool { return false }})
	cfg := shortConfigDir(t)
	settings := config.DefaultConfig()
	settings.DisableLoginBrowserOpen = true
	settings.DangerousAllowPrivateURLs = true
	configtest.WriteConfig(t, cfg, settings)
	out := &minisOutputs{t: t, cfg: cfg, daemonOut: startDebugDaemon(t, cfg)}

	_, refusal := addServerViaRPC(t, addServerParams{
		Client: connect(t, cfg), Name: "svc", URL: credentialedURL(srv.URL, "/mcp"),
	})
	out.add("add_server", refusal)

	if want := "mini add svc --url URL. Replace URL with the user's whole URL"; !strings.Contains(refusal, want) {
		t.Fatalf("add_server = %q, want it to say %q", refusal, want)
	}
	out.assertNoCredentials()
}

func TestIntegrationRedaction_agentAddedLoginFailure_showsNoCredentials(t *testing.T) {
	t.Parallel()
	srv := mcptest.NewHTTP(t, mcptest.Upstream{Authorize: func(mcptest.Request) bool { return false }})
	cfg := shortConfigDir(t)
	configtest.WriteServer(t, cfg, config.ServerConfig{
		Name: "svc", Transport: "http", URL: srv.URL + "/mcp?api_key=" + credentialSentinel, AgentAdded: true,
		Auth: &config.AuthConfig{Type: config.AuthTypeOAuth2, CallbackPort: freeLoopbackPort(t)},
	})
	out := &minisOutputs{t: t, cfg: cfg, daemonOut: startDebugDaemon(t, cfg)}

	failed, _ := parseToolCallResult(connect(t, cfg).mustCall("tools/call", map[string]any{
		"name": "config", "arguments": map[string]any{"action": "login", "server": "svc"},
	}))
	out.add("login", failed)

	if !strings.Contains(failed, "couldn't tell how to log in to it") {
		t.Fatalf("login = %q, want it to fail", failed)
	}
	waitFor(t, "the daemon to log why the login didn't start", func() bool {
		return strings.Contains(out.daemonOut.String(), "login didn't start")
	})
	out.assertNoCredentials()
}

func TestIntegrationRedaction_addServerAlreadySaved_showsNoCredentials(t *testing.T) {
	t.Parallel()
	cfg, _ := oauthRedactionConfig(t, "")
	out := &minisOutputs{t: t, cfg: cfg, daemonOut: startDebugDaemon(t, cfg)}
	agent := connect(t, cfg)

	waitFor(t, "add_server to say svc is already saved, with its URL", func() bool {
		_, refusal := addServerViaRPC(t, addServerParams{Client: agent, Name: "svc", URL: "https://8.8.8.8/mcp"})
		out.add("add_server", refusal)
		return strings.Contains(refusal, "svc is already saved, with the URL http://127.0.0.1")
	})

	out.assertNoCredentials()
}

const refreshRefusalDetail = "refresh grant rejected: refresh_token="

func TestIntegrationRedaction_tokenRefreshFailure_showsNoCredentials(t *testing.T) {
	t.Parallel()
	var rejectAccess atomic.Bool
	out := startRefreshRedactionDaemon(t, &rejectAccess)

	waitFor(t, "the daemon log to report the proactive refresh failure", func() bool {
		return strings.Contains(out.daemonOut.String(), "422 Unprocessable Entity")
	})
	agent := connect(t, out.cfg)
	waitFor(t, "mini to list the tool using the still-valid access token", func() bool {
		return strings.Contains(agent.listTools(), "svc__getData")
	})
	rejectAccess.Store(true)
	reply, failed := agent.execToolAllowError("svc", "getData", nil)
	if !failed {
		t.Errorf("agent reply = %q, want a failed call", reply)
	}
	checkRefreshRefusalOutputs(out, reply)
}

func checkRefreshRefusalOutputs(out *minisOutputs, reply string) {
	out.t.Helper()
	want := refreshRefusalDetail + "[refresh token hidden]"
	out.add("agent reply", reply)
	out.cli("status")
	out.cli("ls", "svc")
	stdout, stderr, _ := runCLI(out.t, out.cfg, "call", "svc", "getData", "{}")
	out.add("mini call", stdout+stderr)
	out.assertNoCredentials()
	for _, output := range []struct{ where, text string }{
		{"daemon log", out.daemonOut.String()},
		{"agent reply", reply},
		{"terminal", stdout + stderr},
	} {
		if !strings.Contains(output.text, want) {
			out.t.Errorf("%s = %q, want %q", output.where, output.text, want)
		}
	}
}

func startRefreshRedactionDaemon(t *testing.T, rejectAccess *atomic.Bool) *minisOutputs {
	t.Helper()
	var metadata map[string]any
	srv := mcptest.NewHTTP(t, mcptest.Upstream{
		Tools: []mcptest.Tool{{Name: "getData"}},
		Intercept: func(w http.ResponseWriter, r *http.Request) bool {
			if doc, ok := metadata[r.URL.Path]; ok {
				testutil.WriteJSON(w, http.StatusOK, doc)
				return true
			}
			return refuseRefreshRepeatingItsToken(w, r) || rejectAccess.Load() && refuseAccessToken(w)
		},
	})
	server, docs := refreshRedactionMetadata(t, srv.URL)
	metadata = docs
	cfg := shortConfigDir(t)
	authtest.SaveToken(t, authtest.TokenFile{ConfigDir: cfg, ServerName: "svc", Server: server, Token: &oauth2.Token{
		AccessToken:  "fake-access",
		RefreshToken: "fake-refresh-" + credentialSentinel,
		Expiry:       time.Now().Add(2 * time.Minute),
	}})
	settings := config.DefaultConfig()
	settings.DisableLoginBrowserOpen = true
	configtest.WriteConfig(t, cfg, settings)
	configtest.WriteServer(t, cfg, server)
	return &minisOutputs{t: t, cfg: cfg, daemonOut: startDebugDaemon(t, cfg)}
}

func refuseRefreshRepeatingItsToken(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path != "/token" {
		return false
	}
	testutil.WriteJSON(
		w,
		http.StatusUnprocessableEntity,
		map[string]string{"detail": refreshRefusalDetail + r.FormValue("refresh_token")},
	)
	return true
}

func refuseAccessToken(w http.ResponseWriter) bool {
	w.Header().Set("WWW-Authenticate", "Bearer")
	w.WriteHeader(http.StatusUnauthorized)
	return true
}

func refreshRedactionMetadata(t *testing.T, origin string) (config.ServerConfig, map[string]any) {
	t.Helper()
	server := config.ServerConfig{
		Name: "svc", Transport: config.TransportHTTP, URL: origin + "/mcp?api_key=" + credentialSentinel,
		Auth: &config.AuthConfig{
			Type: config.AuthTypeOAuth2, ClientID: "client", Issuer: origin,
			AuthURL:  origin + "/authorize?api_key=" + credentialSentinel,
			TokenURL: origin + "/token?api_key=" + credentialSentinel,
		},
	}
	resource, err := auth.CanonicalResourceURI(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	return server, map[string]any{
		"/.well-known/oauth-protected-resource/mcp": map[string]any{
			"resource": resource, "authorization_servers": []string{origin},
		},
		"/.well-known/oauth-authorization-server": map[string]any{
			"issuer": origin, "authorization_endpoint": server.Auth.AuthURL, "token_endpoint": server.Auth.TokenURL,
			"code_challenge_methods_supported": []string{"S256"},
		},
	}
}

func TestIntegrationRedaction_malformedServerFile_showsNoCredentials(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ settings, wantError string }{
		"an unquoted * starts an alias, and yaml's error repeats its whole name": {
			"headers:\n  Authorization: *" + credentialSentinel + "\n", "put quotes around a value that starts with a symbol",
		},
		"a missing space makes the token part of a setting's name": {
			"auth: {type: bearer, token:" + credentialSentinel + "}\n", "unknown setting on line 2",
		},
		"a missing space makes the token part of a header's name": {
			"headers: {Authorization:Bearer " + credentialSentinel + "}\n", "invalid header name on line 2",
		},
		"a whole header typed as auth.header": {
			"auth: {type: apikey, header: 'Authorization: " + credentialSentinel + "', token: x}\n",
			"auth.header must be only a header's name",
		},
		"a missing space makes the token part of a key that is there twice": {
			strings.Repeat("? headers:"+credentialSentinel+"\n", 2), "line 3 repeats a setting from line 2",
		},
		"a missing space makes the token part of a permission's tool name": {
			"permissions: {tools: {get_item:" + credentialSentinel + "}}\n", "each line under tools must be",
		},
		"a token typed as a timeout": {
			"tool_timeout: " + credentialSentinel + "\n", "use a number and a unit",
		},
		"a missing space makes the token part of a projection option": {
			"projections: {get_item: {exclude:" + credentialSentinel + "}}\n", "unknown projection option on line 2",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			checkBrokenServerFileShowsNoCredentials(t, tc.settings, tc.wantError)
		})
	}
}

func checkBrokenServerFileShowsNoCredentials(t *testing.T, settings, wantError string) {
	t.Helper()
	srv := mcptest.NewHTTP(t, mcptest.Upstream{Tools: []mcptest.Tool{{Name: "get_item"}}})
	out := redactionDaemon(t, config.ServerConfig{URL: srv.URL + "/mcp"})
	waitForDaemonServersConnected(t, out.cfg)
	agent := connect(t, out.cfg)
	page := openSvcConfigPage(t, out.cfg)

	testutil.WriteFile(t, config.ServerPath(out.cfg, "svc"), "url: "+srv.URL+"/mcp\n"+settings)
	waitFor(t, "the daemon to log the broken file", func() bool {
		return strings.Contains(out.daemonOut.String(), wantError)
	})
	for _, action := range []string{"get_config", "update_config", "reload", "status"} {
		args := map[string]any{"action": action}
		if strings.HasSuffix(action, "_config") {
			args["server"] = "svc"
		}
		if action == "update_config" {
			args["new_tools"] = "disabled"
		}
		out.add("config "+action, string(agent.mustCall("tools/call", map[string]any{
			"name": "config", "arguments": args,
		})))
	}
	var applied, shown json.RawMessage
	page.do(pageRequest{
		method: http.MethodPost, path: "/api/apply",
		body: `{"tools":{"get_item":"disabled"},"loaded":{"new_tools":"enabled","tools":{}}}`,
	}, &applied)
	page.do(pageRequest{method: http.MethodGet, path: "/api/server"}, &shown)
	out.add("config page Apply", string(applied))
	out.add("config page", string(shown))
	out.cli("status")
	out.cli("ls", "svc")
	out.cli("call", "svc", "get_item", "{}")

	if !strings.Contains(string(shown), wantError) {
		t.Fatalf("config page = %s, want it to say %q", shown, wantError)
	}
	out.assertNoCredentials()
}

func TestIntegrationRedaction_brokenAtStartup_configPageShowsTheMistakeWithoutCredentials(t *testing.T) {
	cfg := shortConfigDir(t)
	configtest.WriteConfig(t, cfg, &config.Config{DisableLoginBrowserOpen: true})
	rawURL := credentialedURL("http://127.0.0.1", "/mcp")
	file := "url: " + rawURL + "\n\npermisions: {}\n" //nolint:misspell // exercise the misspelled settings key
	testutil.WriteFile(t, config.ServerPath(cfg, "svc"), file)
	out := &minisOutputs{t: t, cfg: cfg, daemonOut: startDebugDaemon(t, cfg)}

	page := openSvcConfigPage(t, cfg)
	var shown json.RawMessage
	status := page.do(pageRequest{method: http.MethodGet, path: "/api/server"}, &shown)
	var view configui.ServerView
	mustUnmarshal(t, shown, &view)
	const detail = "svc.yaml: unknown setting on line 3; fix the spelling or delete it"
	if status != http.StatusOK || view.State != configui.StateFailed || !view.Unreadable ||
		view.ConfigProblem == nil || view.ConfigProblem.Detail != detail || view.ConfigProblem.UsesPrevious {
		t.Fatalf(
			"config page HTTP %d = %s; want failed and unreadable with %q and no previous settings",
			status, shown, detail,
		)
	}
	out.add("config page", string(shown))
	out.cli("status")
	out.assertNoCredentials()
}

func configStatus(agent *mcpClient) string {
	return toolCallText(agent.t, agent.mustCall("tools/call", configStatusParams()))
}

func openSvcConfigPage(t *testing.T, cfg string) *configPage {
	t.Helper()
	stdout, stderr, code := runCLI(t, cfg, "config", "svc")
	link := pageURL.FindString(stdout)
	if code != 0 || link == "" {
		t.Fatalf("mini config svc = exit %d, %q %q; want a link", code, stdout, stderr)
	}
	page := openConfigPage(t, link)
	page.startSession()
	return page
}

func tryToolOnConfigPage(t *testing.T, cfg string) string {
	t.Helper()
	page := openSvcConfigPage(t, cfg)
	var reply json.RawMessage
	page.do(pageRequest{method: http.MethodPost, path: "/api/call", body: `{"server":"svc","tool":"get_item"}`}, &reply)
	return string(reply)
}

func bodyHasMethod(r *http.Request, method string) bool {
	return bodyContains(r, `"method":"`+method+`"`)
}

// bodyContains peeks at the request body and puts it back for the fake's own decoding.
func bodyContains(r *http.Request, text string) bool {
	body, err := io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewReader(body))
	return err == nil && bytes.Contains(body, []byte(text))
}

// dropConnection closes the connection without a response, so mini's request fails in net/http.
func dropConnection(w http.ResponseWriter) bool {
	conn, _, err := http.NewResponseController(w).Hijack()
	if err == nil {
		conn.Close() //nolint:errcheck
	}
	return true
}

func waitFor(t *testing.T, what string, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !done() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// startDebugDaemon logs at debug level, so the test checks every line mini can write, not only warnings.
// Run in the foreground, mini writes its log to its output, which the returned buffer collects.
func startDebugDaemon(t *testing.T, cfg string) *syncBuffer {
	t.Helper()
	out := &syncBuffer{}
	cmd := exec.Command(miniBin, "--config", cfg, "daemon", "--log-level", "debug")
	cmd.Stdout, cmd.Stderr = out, out
	stopDaemonsAtCleanup(t, cfg)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stopDaemonProcess(cmd) })
	waitForDaemon(t, cfg)
	return out
}

// A server that publishes no protected resource metadata makes mini fall back to the server URL as the
// OAuth resource, and to the server's origin as its authorization server, which hands out tokens from
// tokens. The resource goes into the login URL mini shows and to the authorization server.
func noMetadataOAuthServer(t *testing.T, tokenURL string) (*config.ServerConfig, *authtest.TokenServer) {
	t.Helper()
	tokens := authtest.NewTokenServer(t)
	tokenURL = cmp.Or(tokenURL, tokens.TokenURL())
	mcp := mcptest.NewHandler(mcptest.Upstream{Tools: []mcptest.Tool{{Name: "getData"}}})
	var origin string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/.well-known/oauth-authorization-server":
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]any{ //nolint:errcheck
				"issuer": origin, "authorization_endpoint": origin + "/authorize", "token_endpoint": tokenURL,
				"code_challenge_methods_supported": []string{"S256"},
			})
		case strings.HasPrefix(r.URL.Path, "/.well-known/"):
			w.WriteHeader(http.StatusNotFound)
		case r.Header.Get("Authorization") == "":
			w.Header().Set("WWW-Authenticate", "Bearer")
			w.WriteHeader(http.StatusUnauthorized)
		default:
			mcp.ServeHTTP(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	origin = srv.URL
	return &config.ServerConfig{
		Name: "svc", Transport: config.TransportHTTP, URL: origin + "/mcp?api_key=" + credentialSentinel,
		Auth: &config.AuthConfig{
			Type: config.AuthTypeOAuth2, Issuer: origin, ClientID: "test-client-id",
			AuthURL: origin + "/authorize", TokenURL: tokenURL, CallbackPort: freeLoopbackPort(t),
		},
	}, tokens
}

func oauthRedactionConfig(t *testing.T, tokenURL string) (cfg string, tokens *authtest.TokenServer) {
	t.Helper()
	server, tokens := noMetadataOAuthServer(t, tokenURL)
	cfg = shortConfigDir(t)
	settings := config.DefaultConfig()
	settings.DisableLoginBrowserOpen = true
	configtest.WriteConfig(t, cfg, settings)
	configtest.WriteServer(t, cfg, *server)
	return cfg, tokens
}

func TestIntegrationRedaction_successfulLogin_sendsAndShowsNoCredentials(t *testing.T) {
	t.Parallel()
	cfg, tokens := oauthRedactionConfig(t, "")
	out := &minisOutputs{t: t, cfg: cfg}

	run, err := runMiniLogin(t, cfg)
	if err != nil {
		t.Fatalf("mini login: %v (output %q)", err, run.after)
	}
	out.add("login URL", run.authURL)
	out.add("mini login", run.authorized+"\n"+strings.Join(run.after, "\n"))
	tokens.Mu.Lock()
	sentResource := tokens.LastResource
	tokens.Mu.Unlock()
	out.add("token request resource", sentResource)

	if resource := authURLResource(t, run.authURL); resource == "" || sentResource != resource {
		t.Fatalf(
			"authorize resource %q, token resource %q: want the same non-empty resource in both",
			resource,
			sentResource,
		)
	}
	out.assertNoCredentials()
}

func TestIntegrationRedaction_startAuth_returnsNoCredentials(t *testing.T) {
	t.Parallel()
	cfg, _ := oauthRedactionConfig(t, "")
	out := &minisOutputs{t: t, cfg: cfg, daemonOut: startDebugDaemon(t, cfg)}

	agent := connect(t, cfg)
	started := toolCallText(t, agent.mustCall("tools/call", map[string]any{
		"name": "config", "arguments": map[string]any{"action": "login", "server": "svc"},
	}))
	out.add("config login", started)

	var reply struct{ URL string }
	mustUnmarshal(t, []byte(started), &reply)
	if authURLResource(t, reply.URL) == "" {
		t.Fatalf("login action = %q, want a login URL with a resource", started)
	}
	out.assertNoCredentials()
}

func authURLResource(t *testing.T, authURL string) string {
	t.Helper()
	parsed, err := url.Parse(authURL)
	if err != nil {
		t.Fatalf("login URL %q: %v", authURL, err)
	}
	return parsed.Query().Get("resource")
}

func TestIntegrationRedaction_failedTokenExchange_showsNoCredentials(t *testing.T) {
	t.Parallel()
	t.Run("untrusted certificate", func(t *testing.T) {
		untrusted := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
		t.Cleanup(untrusted.Close)
		checkFailedTokenExchange(t, untrusted.URL, "certificate")
	})
	t.Run("provider echoes authorization code", func(t *testing.T) {
		provider := testutil.Serve(t, func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "request code: "+r.FormValue("code"), http.StatusUnprocessableEntity)
		})
		checkFailedTokenExchange(t, provider.URL, "request code: [login code hidden]")
	})
}

func checkFailedTokenExchange(t *testing.T, tokenURL, want string) {
	t.Helper()
	cfg, _ := oauthRedactionConfig(t, tokenURL+"/token?key="+credentialSentinel)
	out := &minisOutputs{t: t, cfg: cfg}

	cmd, output := startRedactionLogin(t, cfg)
	waitFor(t, "mini login to print the login URL", func() bool { return strings.Contains(output.String(), "http") })
	authURL := loginURLIn(t, output.String())
	page := resultPage(authtest.Authorize(t, authURL, "fake-auth-code-"+credentialSentinel))
	out.add("result page", page)
	cmd.Wait() //nolint:errcheck // the login is meant to fail
	out.add("mini login", output.String())

	if !strings.Contains(output.String(), want) || !strings.Contains(page, want) {
		t.Fatalf("want %q in the terminal and result page, got terminal %q and page %q", want, output.String(), page)
	}
	out.assertNoCredentials()
}

func startRedactionLogin(t *testing.T, cfg string) (*exec.Cmd, *syncBuffer) {
	t.Helper()
	cmd := exec.Command(miniBin, "--config", cfg, "login", "svc")
	output := &syncBuffer{}
	cmd.Stdout, cmd.Stderr = output, output
	stopDaemonsAtCleanup(t, cfg)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cmd.Process.Kill() //nolint:errcheck // it has exited unless the test failed first
		cmd.Wait()         //nolint:errcheck
	})
	return cmd, output
}

func loginURLIn(t *testing.T, output string) string {
	t.Helper()
	for line := range strings.Lines(output) {
		if i := strings.Index(line, "http"); i >= 0 && strings.Contains(line, "redirect_uri") {
			return strings.Fields(line[i:])[0]
		}
	}
	t.Fatalf("no login URL in %q", output)
	return ""
}

// resultPage is the page the browser shows for a failed login, which the callback writes directly.
func resultPage(callback *http.Response) string {
	if callback == nil {
		return ""
	}
	defer callback.Body.Close()
	body, _ := io.ReadAll(callback.Body)
	return string(body)
}

func TestIntegrationRedaction_cliDialFailureThroughDaemon(t *testing.T) {
	for _, args := range [][]string{{"call", "svc", "get_item"}, {"ls", "svc"}} {
		t.Run(args[0], func(t *testing.T) { checkDialFailureShowsNoCredentials(t, args) })
	}
}

func checkDialFailureShowsNoCredentials(t *testing.T, args []string) {
	t.Helper()
	cfg := shortConfigDir(t)
	configtest.WriteConfig(t, cfg, &config.Config{DisableLoginBrowserOpen: true})
	upstream := newFakeHTTPMCP(t, nil)
	writeHTTPServer(t, cfg, httpServerParams{ServerName: "svc", URL: upstream.srv.URL + "?key=" + credentialSentinel})
	startDaemon(t, cfg)
	upstream.srv.Close()
	out, stderr, code := runCLI(t, cfg, args...)
	if code == 0 || !strings.Contains(stderr, "Nothing is answering at "+upstream.srv.URL) {
		t.Fatalf("dial failure: %d %s %s", code, out, stderr)
	}
	if strings.Contains(out+stderr, credentialSentinel) {
		t.Fatal("daemon error exposed URL credentials")
	}
}
