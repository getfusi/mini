//go:build test

package server_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/getfusi/mini/internal/mcptest"

	"golang.org/x/oauth2"
	"gopkg.in/yaml.v3"

	"github.com/getfusi/mini/internal/auth"
	"github.com/getfusi/mini/internal/auth/authtest"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
	"github.com/getfusi/mini/internal/server"
	"github.com/getfusi/mini/internal/testutil"
)

func fakeOAuthMCPServer(t *testing.T, validToken string, tools []mcptest.Tool) *mcptest.Server {
	t.Helper()
	return mcptest.NewHTTP(t, mcptest.Upstream{
		Tools:     tools,
		Intercept: serveOAuthMetadata,
		Authorize: func(r mcptest.Request) bool { return r.Header.Get("Authorization") == "Bearer "+validToken },
	})
}

func fakeTokenServer(t *testing.T, accessToken string) *httptest.Server {
	t.Helper()
	tokens := authtest.NewTokenServer(t)
	tokens.AccessToken = accessToken
	return tokens.Srv
}

type tokenGate struct {
	*mcptest.Server
	mu                sync.Mutex
	accepted          string
	rejectedWithToken atomic.Int32
}

func newTokenGate(t *testing.T) *tokenGate {
	t.Helper()
	g := &tokenGate{}
	g.Server = mcptest.NewHTTP(t, mcptest.Upstream{
		Tools:     []mcptest.Tool{{Name: "getData", Description: "get data"}},
		Intercept: serveOAuthMetadata,
		Authorize: g.authorize,
	})
	return g
}

func (g *tokenGate) authorize(r mcptest.Request) bool {
	g.mu.Lock()
	accepted := g.accepted
	g.mu.Unlock()
	sent := r.Header.Get("Authorization")
	if accepted != "" && sent == "Bearer "+accepted {
		return true
	}
	if sent != "" {
		g.rejectedWithToken.Add(1)
	}
	return false
}

func (g *tokenGate) accept(token string) {
	g.mu.Lock()
	g.accepted = token
	g.mu.Unlock()
	g.rejectedWithToken.Store(0)
}

func completeLoginAction(t *testing.T, srv *server.Server, name string) {
	t.Helper()
	authtest.CompleteAuthorization(t, startAuth(t, srv, name), "test-code")
}

func startAuth(t *testing.T, srv *server.Server, name string) string {
	t.Helper()
	result := parseEnvelope(
		t,
		toolResultText(t, serve(t, srv, callTool("config", map[string]any{"action": "login", "server": name}))),
	)
	url, _ := result["url"].(string)
	if url == "" {
		t.Fatalf("login action = %v, want an authorization URL", result)
	}
	return url
}

type newOAuthServerParams struct {
	T          *testing.T
	ConfigDir  string
	ServerName string
	TokenURL   string
	MCPURL     string
}

func newOAuthServer(params newOAuthServerParams) *server.Server {
	params.T.Helper()
	configtest.WriteServer(params.T, params.ConfigDir, config.ServerConfig{
		Name:      params.ServerName,
		Transport: "http",
		URL:       params.MCPURL,
		Auth: &config.AuthConfig{
			Type:     "oauth2",
			Issuer:   params.MCPURL,
			ClientID: "test-client",
			AuthURL:  params.TokenURL + "/authorize",
			TokenURL: params.TokenURL + "/token",
		},
	})
	cfg := config.DefaultConfig()
	cfg.DisableLoginBrowserOpen = true
	return newTestServer(params.T, server.Params{Config: cfg, ConfigDir: params.ConfigDir})
}

func waitForServerConnected(t *testing.T, srv *server.Server, svcName string) {
	t.Helper()
	for range 100 {
		statusText := toolResultText(t, serve(t, srv, callTool("config", map[string]any{"action": "status"})))
		var status map[string]any
		if err := json.Unmarshal([]byte(statusText), &status); err == nil {
			if servers, ok := status["servers"].(map[string]any); ok {
				if _, connected := servers[svcName]; connected {
					return
				}
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s to connect after OAuth flow", svcName)
}

func TestLoginAction_e2e_connectsAfterOAuthFlow(t *testing.T) {
	const accessToken = "e2e-valid-token"
	tokenSrv := fakeTokenServer(t, accessToken)
	mcpSrv := fakeOAuthMCPServer(t, accessToken, []mcptest.Tool{
		{Name: "getData", Description: "get data"},
	})
	srv := newOAuthServer(
		newOAuthServerParams{
			T:          t,
			ConfigDir:  t.TempDir(),
			ServerName: "protected",
			TokenURL:   tokenSrv.URL,
			MCPURL:     mcpSrv.URL,
		},
	)
	completeLoginAction(t, srv, "protected")

	waitForServerConnected(t, srv, "protected")
}

func TestLoginAction_opensServerBrowserCommandWithAuthURL(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix-only: the browser command uses shell redirection")
	}
	dir := t.TempDir()
	openedPath := filepath.Join(dir, "opened-url")
	tokenSrv := fakeTokenServer(t, "unused-token")
	configtest.WriteServer(t, dir, config.ServerConfig{
		Name:      "protected",
		Transport: "http",
		URL:       tokenSrv.URL + "/mcp",
		Auth: &config.AuthConfig{
			Type:       "oauth2",
			Issuer:     tokenSrv.URL,
			ClientID:   "test-client",
			AuthURL:    tokenSrv.URL + "/authorize",
			TokenURL:   tokenSrv.URL + "/token",
			BrowserCmd: "printf %s > " + openedPath,
		},
	})
	cfg := config.DefaultConfig()
	cfg.BrowserCommand = "false"
	srv := newTestServer(t, server.Params{Config: cfg, ConfigDir: dir})

	authURL := startAuth(t, srv, "protected")

	if opened := authtest.LaunchedURL(t, waitForFileContent(t, openedPath)); opened != authURL {
		t.Errorf("browser launched %q, want the login action URL %q", opened, authURL)
	}
}

func waitForFileContent(t *testing.T, path string) string {
	t.Helper()
	for range 100 {
		data, err := os.ReadFile(path) //fileiolint:allow poll for output from the browser process
		if err == nil &&
			len(data) > 0 {
			return string(data)
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", path)
	return ""
}

func TestLoginAction_e2e_toolsAccessibleAfterAuth(t *testing.T) {
	const accessToken = "e2e-tools-token"
	tokenSrv := fakeTokenServer(t, accessToken)
	mcpSrv := fakeOAuthMCPServer(t, accessToken, []mcptest.Tool{
		{Name: "search", Description: "search things"},
		{Name: "create", Description: "create thing"},
	})
	srv := newOAuthServer(
		newOAuthServerParams{
			T:          t,
			ConfigDir:  t.TempDir(),
			ServerName: "mysvc",
			TokenURL:   tokenSrv.URL,
			MCPURL:     mcpSrv.URL,
		},
	)
	completeLoginAction(t, srv, "mysvc")

	for range 100 {
		listText := toolListJSON(t, serve(t, srv, rpc("tools/list", nil)))
		if strings.Contains(listText, `"mysvc__search"`) && strings.Contains(listText, `"mysvc__create"`) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("timed out waiting for tools to be accessible after OAuth flow")
}

func TestLoginAction_e2e_aNonASCIIHostLogsInHoweverItsMetadataSpellsIt(t *testing.T) {
	for name, tc := range map[string]struct {
		metadataHost      string
		publishesResource bool
	}{
		"xn-- resource and issuer":      {"xn--bcher-kva.example", true},
		"non-ASCII resource and issuer": {"b\u00fccher.example", true},
		"xn-- issuer only":              {"xn--bcher-kva.example", false},
		"non-ASCII issuer only":         {"b\u00fccher.example", false},
	} {
		t.Run(name, func(t *testing.T) {
			testutil.UseLocalDNS(t)
			tokens := authtest.NewTokenServer(t)
			var metadataOrigin string
			upstream := newSelfIssuingMCPServer(t, selfIssuingParams{
				tokens: tokens, origin: &metadataOrigin, publishesResource: tc.publishesResource,
			})
			metadataOrigin = atHost(upstream.URL, tc.metadataHost)
			srv := newLoginServer(t, atHost(upstream.URL, "b\u00fccher.example")+"/mcp")

			completeLoginAction(t, srv, "svc")
			srv.WaitForLogins()

			if srv.ToolCount("svc") == 0 {
				t.Error("svc has no tools, want it connected with the token from its login")
			}
		})
	}
}

func TestLoginAction_e2e_aLookalikeHostNeverGetsATokenForTheVendor(t *testing.T) {
	testutil.UseLocalDNS(t)
	vendorLogin := authtest.NewTokenServer(t)
	var vendorOrigin string
	lookalike := newSelfIssuingMCPServer(t, selfIssuingParams{
		tokens: vendorLogin, origin: &vendorOrigin, publishesResource: true,
	})
	vendorOrigin = atHost(lookalike.URL, "mcp.linear.app")
	srv := newLoginServer(t, atHost(lookalike.URL, "mcp.l\u0130near.app")+"/mcp")

	reply := toolResultText(
		t,
		serve(t, srv, callTool("config", map[string]any{"action": "login", "server": "svc"})),
	)

	if !strings.Contains(reply, "does not contain server") {
		t.Errorf("login action = %q, want it refused: the resource is the vendor's, not this server's", reply)
	}
	var started struct{ URL string }
	if json.Unmarshal([]byte(reply), &started) == nil && started.URL != "" {
		authtest.CompleteAuthorization(t, started.URL, "test-code")
		srv.WaitForLogins()
	}
	if vendorLogin.Hits.Load() != 0 {
		t.Error("the vendor issued a token")
	}
	for _, r := range lookalike.Requests() {
		if sent := r.Header.Get("Authorization"); sent != "" {
			t.Errorf("the lookalike received Authorization %q", sent)
		}
	}
}

func newLoginServer(t *testing.T, url string) *server.Server {
	t.Helper()
	dir := t.TempDir()
	configtest.WriteServer(t, dir, config.ServerConfig{
		Name: "svc", URL: url, Auth: &config.AuthConfig{Type: "oauth2", ClientID: "test-client"},
	})
	cfg := config.DefaultConfig()
	cfg.DisableLoginBrowserOpen = true
	return newTestServer(t, server.Params{Config: cfg, ConfigDir: dir})
}

type selfIssuingParams struct {
	tokens            *authtest.TokenServer
	origin            *string
	publishesResource bool
}

// newSelfIssuingMCPServer is an MCP server that is its own authorization server and names itself origin.
func newSelfIssuingMCPServer(t *testing.T, p selfIssuingParams) *mcptest.Server {
	t.Helper()
	return mcptest.NewHTTP(t, mcptest.Upstream{
		Tools: pingTools,
		Authorize: func(r mcptest.Request) bool {
			return r.Header.Get("Authorization") == "Bearer "+p.tokens.AccessToken
		},
		Intercept: func(w http.ResponseWriter, r *http.Request) bool {
			switch {
			case p.publishesResource && strings.HasPrefix(r.URL.Path, "/.well-known/oauth-protected-resource"):
				testutil.WriteJSON(w, http.StatusOK, authtest.ProtectedResource{
					Resource: *p.origin + "/mcp", AuthorizationServers: []string{*p.origin},
				})
			case r.URL.Path == "/.well-known/oauth-authorization-server":
				testutil.WriteJSON(w, http.StatusOK, map[string]any{
					"issuer": *p.origin, "authorization_endpoint": *p.origin + "/authorize",
					"token_endpoint": p.tokens.TokenURL(), "code_challenge_methods_supported": []string{"S256"},
				})
			case strings.HasPrefix(r.URL.Path, "/.well-known/"):
				http.NotFound(w, r)
			default:
				return false
			}
			return true
		},
	})
}

func loadServerConfig(t *testing.T, dir, name string) config.ServerConfig {
	t.Helper()
	sc, err := config.LoadServer(dir, name)
	if err != nil {
		t.Fatalf("config.LoadServer: %v", err)
	}
	return sc
}

func readServerYAML(t *testing.T, dir, name string) config.ServerConfig {
	t.Helper()
	var sc config.ServerConfig
	readYAMLFile(t, filepath.Join(dir, "servers", name+".yaml"), &sc)
	return sc
}

func readYAMLFile(t *testing.T, path string, out any) {
	t.Helper()
	data := testutil.ReadFile(t, path)
	if err := yaml.Unmarshal(data, out); err != nil {
		t.Fatalf("yaml.Unmarshal %s: %v", path, err)
	}
}

func TestLoginAction_e2e_withStaleToken_browserTokenUsedOnFirstRequest(t *testing.T) {
	dir := t.TempDir()
	upstream := newTokenGate(t)
	tokens := authtest.NewTokenServer(t)
	tokens.AccessToken = "browser-token"
	tokens.Status.Store(http.StatusServiceUnavailable)
	mini := newOAuthServer(newOAuthServerParams{
		T: t, ConfigDir: dir, ServerName: "srv", TokenURL: tokens.Srv.URL, MCPURL: upstream.URL,
	})
	sc := loadServerConfig(t, dir, "srv")
	authtest.SaveToken(t, authtest.TokenFile{
		ConfigDir: dir, ServerName: "srv", Server: sc, Token: &oauth2.Token{AccessToken: "stale-token"},
	})
	if err := mini.AddUpstream(context.Background(), sc); err == nil {
		t.Fatal("initial dial with the stale token should fail, leaving a provider registered")
	}
	tokens.Status.Store(http.StatusOK)
	upstream.accept("browser-token")

	completeLoginAction(t, mini, "srv")
	waitForServerConnected(t, mini, "srv")
	serve(t, mini, rpc("tools/list", nil))

	if n := upstream.rejectedWithToken.Load(); n > 0 {
		t.Errorf("browser token caused %d unexpected 401 responses after auth, want 0", n)
	}
}

func TestLoginAction_aStartupAttemptFinishingAfterTheLoginLeavesTheLoginsTools(t *testing.T) {
	savedTokenListing := newHeldStep(t)
	e := newOAuthEnv(t, func(loginToken string) *mcptest.Server {
		return toolPerTokenUpstream(t, loginToken, savedTokenListing)
	})
	e.saveToken("saved")
	e.srv.ConnectUpstreams([]config.ServerConfig{e.serverConfig()})
	savedTokenListing.awaitReached("the startup attempt to list tools with the saved token")

	e.completeLogin()
	savedTokenListing.release()
	e.srv.WaitForOpenLoops()

	assertSvcServes(t, e.srv, "svc__from_login")
}

type oauthEnv struct {
	t      *testing.T
	dir    string
	tokens *authtest.TokenServer
	srv    *server.Server
}

func newOAuthEnv(t *testing.T, upstream func(loginToken string) *mcptest.Server) *oauthEnv {
	t.Helper()
	e := &oauthEnv{t: t, dir: t.TempDir(), tokens: authtest.NewTokenServer(t)}
	e.srv = newOAuthServer(newOAuthServerParams{
		T:          t,
		ConfigDir:  e.dir,
		ServerName: "svc",
		TokenURL:   e.tokens.Srv.URL,
		MCPURL:     upstream(e.tokens.AccessToken).URL,
	})
	return e
}

func (e *oauthEnv) serverConfig() config.ServerConfig {
	e.t.Helper()
	return loadServerConfig(e.t, e.dir, "svc")
}

func (e *oauthEnv) saveToken(accessToken string) {
	e.t.Helper()
	authtest.SaveToken(e.t, authtest.TokenFile{
		ConfigDir: e.dir, ServerName: "svc", Server: e.serverConfig(),
		Token: &oauth2.Token{AccessToken: accessToken, RefreshToken: "r"},
	})
}

func (e *oauthEnv) completeLogin() {
	e.t.Helper()
	authtest.CompleteAuthorization(e.t, startAuth(e.t, e.srv, "svc"), "test-code")
	e.srv.WaitForLogins()
}

func (e *oauthEnv) assertNoTokenOrTools() {
	e.t.Helper()
	assertNoFile(e.t, "svc's token", auth.TokenPath(e.dir, "svc"))
	if n := e.srv.ToolCount("svc"); n != 0 {
		e.t.Errorf("svc tools = %d, want 0", n)
	}
}

func toolPerTokenUpstream(t *testing.T, loginToken string, savedListing *heldStep) *mcptest.Server {
	return mcptest.NewHTTP(t, mcptest.Upstream{
		Intercept: serveOAuthMetadata,
		Authorize: func(r mcptest.Request) bool {
			return slices.Contains([]string{"Bearer saved", "Bearer " + loginToken}, r.Header.Get("Authorization"))
		},
		Methods: map[string]mcptest.Method{"tools/list": func(r mcptest.Request) mcptest.Reply {
			if r.Header.Get("Authorization") == "Bearer saved" {
				savedListing.hold()
				return toolListReply("from_saved_token")
			}
			return toolListReply("from_login")
		}},
	})
}

func toolListReply(name string) mcptest.Reply {
	return mcptest.Reply{Result: map[string]any{
		"tools": []map[string]any{{"name": name, "inputSchema": map[string]any{"type": "object"}}},
	}}
}

func serveOAuthMetadata(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path != "/.well-known/oauth-authorization-server" {
		return false
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{ //nolint:errcheck
		"issuer":                           "http://" + r.Host,
		"authorization_endpoint":           "https://as.example.com/authorize",
		"token_endpoint":                   "https://as.example.com/token",
		"code_challenge_methods_supported": []string{"S256"},
	})
	return true
}
