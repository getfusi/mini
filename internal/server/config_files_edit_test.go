//go:build test

package server_test

import (
	"maps"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/auth/authtest"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/mcptest"
	"github.com/getfusi/mini/internal/testutil"
	"github.com/getfusi/mini/internal/transport"
)

const reconnectedLog = "reconnecting server with its changed settings"

var otherTools = []mcptest.Tool{{Name: "pong", Description: "pong"}}

func TestServerReload_editedHeader_reconnectsOnce(t *testing.T) {
	e := newServerReloadEnv(t)
	e.startWithServers("svc")

	e.writeServer(config.ServerConfig{
		Name: "svc", Transport: "http", URL: e.upstream.URL, Headers: map[string]string{"X-Key": "rotated"},
	})
	e.advanceTick()
	e.srv.WaitForOpenLoops()
	e.advanceTick()

	e.assertConnected("svc")
	if got := strings.Count(e.logs.String(), reconnectedLog); got != 1 {
		t.Errorf("svc reconnected %d times, want once", got)
	}
}

func TestServerReload_editedURL_servesTheNewServersTools(t *testing.T) {
	e := newServerReloadEnv(t)
	moved := mcptest.NewHTTP(t, mcptest.Upstream{Tools: otherTools})
	e.startWithServers("svc")

	e.writeServer(config.ServerConfig{Name: "svc", Transport: "http", URL: moved.URL})
	e.advanceTick()
	e.srv.WaitForOpenLoops()

	tools := toolsList(t, e.srv)
	if !containsName(tools, "svc__pong") || containsName(tools, "svc__ping") {
		t.Errorf("tools = %v, want the moved server's svc__pong only", toolNames(tools))
	}
}

func TestServerReload_caseOnlyRename_retiresOldToolNames(t *testing.T) {
	e := newServerReloadEnv(t)
	e.startWithServers("Svc")
	e.removeServerFile("Svc")
	sc := config.ServerConfig{Name: "svc", Transport: "http", URL: e.upstream.URL}
	e.writeServer(sc)
	e.advanceTick()
	e.srv.WaitForOpenLoops()
	assertSvcServes(t, e.srv, "svc__ping")

	sc.Permissions = &config.PermissionsConfig{Tools: map[string]config.Permission{"ping": "disabled"}}
	e.writeServer(sc)
	e.advanceTick()
	if tools := toolsList(t, e.srv); containsName(tools, "Svc__ping") || containsName(tools, "svc__ping") {
		t.Errorf("tools after disabling ping = %v, want neither spelling of ping", toolNames(tools))
	}
	resp := serve(t, e.srv, callTool("Svc__ping", map[string]any{}))
	if got := e.upstream.Count("tools/call"); got != 0 {
		t.Errorf("upstream calls through the old name = %d, want 0", got)
	}
	requireRPCError(
		requireRPCErrorParams{T: t, Resp: resp, WantCode: transport.CodeInvalidParams, WantSubstr: "not found"},
	)
}

func TestServerReload_repeatedEdits_endOnTheLatestURLWithOneConnectPerAppliedEdit(t *testing.T) {
	e := newServerReloadEnv(t)
	second, latest := upstreamServing(t, "second"), upstreamServing(t, "latest")
	e.startWithServers("svc")

	e.writeServer(config.ServerConfig{Name: "svc", Transport: "http", URL: second.URL})
	e.advanceTick()
	e.srv.WaitForOpenLoops()
	e.writeServer(config.ServerConfig{Name: "svc", Transport: "http", URL: latest.URL})
	e.advanceTick()
	e.srv.WaitForOpenLoops()
	e.advanceTick()
	e.srv.WaitForOpenLoops()

	assertSvcServes(t, e.srv, "svc__latest")
	connects := map[string]int{
		"first": e.upstream.Count("initialize"), "second": second.Count("initialize"),
		"latest": latest.Count("initialize"),
	}
	if want := map[string]int{"first": 1, "second": 1, "latest": 1}; !maps.Equal(connects, want) {
		t.Errorf("connects per upstream = %v, want %v", connects, want)
	}
}

func upstreamServing(t *testing.T, tool string) *mcptest.Server {
	return mcptest.NewHTTP(t, mcptest.Upstream{Tools: []mcptest.Tool{{Name: tool}}})
}

func TestServerReload_editsThatChangeNoSettings_keepTheConnection(t *testing.T) {
	edits := map[string]func(e *serverReloadEnv){
		"projections": func(e *serverReloadEnv) {
			e.writeServer(config.ServerConfig{
				Name: "svc", Transport: "http", URL: e.upstream.URL,
				Projections: map[string]*config.ProjectionConfig{"ping": {IncludeOnly: []string{"a"}}},
			})
		},
		"a comment": func(e *serverReloadEnv) {
			testutil.WriteFile(e.t, e.serverPath("svc"), "# moved here\ntransport: http\nurl: "+e.upstream.URL+"\n")
		},
	}
	for name, edit := range edits {
		t.Run(name, func(t *testing.T) {
			e := newServerReloadEnv(t)
			e.startWithServers("svc")

			edit(e)
			e.advanceTick()
			e.advanceTick()

			if strings.Contains(e.logs.String(), reconnectedLog) {
				t.Errorf("an edit that changes no settings reconnected svc; logs:\n%s", e.logs.String())
			}
			e.assertConnected("svc")
		})
	}
}

func TestServerReload_aMistypedProjection_keepsTheAliasAndAppliesTheEditedPermission(t *testing.T) {
	e := newServerReloadEnv(t)
	e.upstream = mcptest.NewHTTP(t, mcptest.Upstream{Tools: append(slices.Clone(pingTools), otherTools...)})
	e.writeServer(config.ServerConfig{
		Name: "svc", Transport: "http", URL: e.upstream.URL,
		Projections: map[string]*config.ProjectionConfig{"ping": {Alias: "check"}},
	})
	e.connectConfigured()
	e.startPoller()
	if before := toolsList(t, e.srv); !containsName(before, "svc__pong") || !containsName(before, "svc__check") {
		t.Fatalf("tools before the edit = %v, want svc__pong and svc__check", toolNames(before))
	}

	testutil.WriteFile(t, e.serverPath("svc"), "transport: http\nurl: "+e.upstream.URL+
		"\npermissions:\n  tools: {pong: disabled}\nprojections:\n  ping:\n    include_only: 5\n")
	e.advanceTick()

	tools := toolsList(t, e.srv)
	if containsName(tools, "svc__pong") {
		t.Errorf("tools = %v, want svc__pong disabled by the edit", toolNames(tools))
	}
	if !containsName(tools, "svc__check") {
		t.Errorf("tools = %v, want ping still listed under its alias svc__check", toolNames(tools))
	}
	if got := strings.Count(e.logs.String(), "projections fail to load"); got != 1 {
		t.Errorf("logged %d projection warnings, want 1; logs:\n%s", got, e.logs.String())
	}
}

func TestServerReload_permissionsMiniWouldIgnore_keepTheToolDisabled(t *testing.T) {
	e := newServerReloadEnv(t)
	e.upstream = mcptest.NewHTTP(t, mcptest.Upstream{Tools: append(slices.Clone(pingTools), otherTools...)})
	settings := "url: " + e.upstream.URL + "\npermissions: {new_tools: disabled, tools: {pong: enabled}}\n"
	testutil.WriteFile(t, e.serverPath("svc"), settings)
	e.connectConfigured()
	e.startPoller()

	testutil.WriteFile(t, e.serverPath("svc"), "  "+settings)
	e.advanceTick()

	tools := toolsList(t, e.srv)
	if containsName(tools, "svc__ping") || !containsName(tools, "svc__pong") {
		t.Errorf("tools = %v, want svc__ping still disabled and svc__pong still listed", toolNames(tools))
	}
	if !strings.Contains(e.logs.String(), "mini reads only the first part of this file") {
		t.Errorf("logs don't say why the edit was refused:\n%s", e.logs.String())
	}
}

func TestServerReload_aNonASCIIHost_isNeverConnectedOrLoggedInTo(t *testing.T) {
	e := newServerReloadEnv(t)
	e.startWithServers("edited")
	const lookalike = "https://l\u0130near.invalid/mcp"

	e.writeServer(config.ServerConfig{Name: "edited", Transport: "http", URL: lookalike})
	e.writeServer(config.ServerConfig{Name: "added", Transport: "http", URL: lookalike})
	e.advanceTick()

	e.assertConnected("edited")
	if logs := e.logs.String(); strings.Contains(logs, reconnectedLog) ||
		strings.Contains(logs, "server added by config change") ||
		strings.Count(logs, "non-ASCII character, U+0130") != 2 {
		t.Errorf("want both files refused and neither server started; logs:\n%s", logs)
	}
	for _, name := range []string{"edited", "added"} {
		reply := toolResultText(
			t,
			serve(t, e.srv, callTool("config", map[string]any{"action": "login", "server": name})),
		)
		if !strings.Contains(reply, "non-ASCII character, U+0130") {
			t.Errorf("login to %s = %q, want it refused for the host", name, reply)
		}
	}
}

func TestServerReload_aHeaderFromTheEnvironment_isNotAnEdit(t *testing.T) {
	t.Setenv("MINI_TEST_KEY", "from-env")
	e := newServerReloadEnv(t)
	e.writeServer(config.ServerConfig{
		Name: "svc", Transport: "http", URL: e.upstream.URL, Headers: map[string]string{"X-Key": "${MINI_TEST_KEY}"},
	})
	e.connectConfigured()
	e.startPoller()
	e.advanceTick()

	if strings.Contains(e.logs.String(), reconnectedLog) {
		t.Errorf("a ${VAR} header made the first check reconnect svc; logs:\n%s", e.logs.String())
	}
}

func TestServerReload_aServerStillRetrying_reconnectsToTheFixedURL(t *testing.T) {
	e := newServerReloadEnv(t)
	gone := httptest.NewServer(nil)
	gone.Close()
	e.writeServer(config.ServerConfig{Name: "svc", Transport: "http", URL: gone.URL})
	e.srv.ConnectUpstreams([]config.ServerConfig{{Name: "svc", Transport: "http", URL: gone.URL}})
	e.waitForRetryBackoff()
	e.startPoller()

	e.writeServer(config.ServerConfig{Name: "svc", Transport: "http", URL: e.upstream.URL})
	e.advanceTick()

	eventually(t, func() bool { return e.srv.ToolCount("svc") > 0 })
}

func TestServerReload_trustingAServerAnAgentAdded_startsIt(t *testing.T) {
	e := newServerReloadEnv(t)
	echomcp := testutil.Binary(t, "ECHOMCP_BIN")
	e.writeServer(config.ServerConfig{Name: "svc", Command: echomcp, AgentAdded: true})
	e.connectConfigured()
	e.startPoller()
	e.assertRemoved("svc")

	e.writeServer(config.ServerConfig{Name: "svc", Command: echomcp})
	e.advanceTick()
	e.srv.WaitForOpenLoops()

	e.assertConnected("svc")
}

func TestServerReload_aLoginStartedAfterAnEdit_survivesAndIsKept(t *testing.T) {
	e := startOAuthReloadEnv(t)

	e.writeOAuthServer("read")
	authURL := startAuth(t, e.srv, "svc")
	e.advanceTick()
	authtest.CompleteAuthorization(t, authURL, "code")
	waitForServerConnected(t, e.srv, "svc")
	e.advanceTick()

	if strings.Contains(e.logs.String(), reconnectedLog) {
		t.Errorf("a check reconnected svc around a login for its current file; logs:\n%s", e.logs.String())
	}
}

func TestServerReload_aServerConnectedByALogin_isRemovedWithItsFile(t *testing.T) {
	e := startOAuthReloadEnv(t)
	authtest.CompleteAuthorization(t, startAuth(t, e.srv, "svc"), "code")
	waitForServerConnected(t, e.srv, "svc")

	e.removeServerFile("svc")
	e.advanceTick()

	e.assertRemoved("svc")
}

func TestServerReload_anEditCancelsALoginStartedForTheOldFile(t *testing.T) {
	e := startOAuthReloadEnv(t)

	authURL := startAuth(t, e.srv, "svc")
	e.writeOAuthServer("read")
	e.advanceTick()
	e.srv.WaitForOpenLoops()
	authtest.CompleteAuthorization(t, authURL, "code")
	e.srv.WaitForLogins()

	if hits := e.tokens.Hits.Load(); hits != 0 {
		t.Errorf("token endpoint hit %d times: the login for the old file finished after the edit", hits)
	}
	if e.srv.ToolCount("svc") != 0 {
		t.Error("svc connected with a login started for its old file")
	}
}

type oauthReloadEnv struct {
	*serverReloadEnv
	tokens      *authtest.TokenServer
	upstreamURL string
}

func startOAuthReloadEnv(t *testing.T) *oauthReloadEnv {
	t.Helper()
	tokens := authtest.NewTokenServer(t)
	cfg := config.DefaultConfig()
	cfg.DisableLoginBrowserOpen = true
	e := &oauthReloadEnv{
		serverReloadEnv: &serverReloadEnv{reloadEnv: buildReloadEnvWithConfig(t, evalTempDir(t), cfg)},
		tokens:          tokens,
		upstreamURL:     fakeOAuthMCPServer(t, tokens.AccessToken, pingTools).URL,
	}
	e.writeOAuthServer()
	e.startPoller()
	e.srv.WaitForOpenLoops()
	return e
}

func (e *oauthReloadEnv) writeOAuthServer(scopes ...string) {
	e.writeServer(config.ServerConfig{Name: "svc", Transport: "http", URL: e.upstreamURL, Auth: &config.AuthConfig{
		Type: "oauth2", Issuer: e.upstreamURL, ClientID: "test-client", Scopes: scopes,
		AuthURL: e.tokens.Srv.URL + "/authorize", TokenURL: e.tokens.Srv.URL + "/token",
	}})
}

func TestServerReload_anEditThatFailsToConnect_tellsAgentsTheToolsAreGone(t *testing.T) {
	e := newServerReloadEnv(t)
	e.startWithServers("svc")
	agent := openAgent(t, e.srv)

	e.writeServer(config.ServerConfig{
		Name:      "svc",
		Transport: "http",
		URL:       e.upstream.URL,
		Headers:   map[string]string{"X-Key": "${MINI_TEST_UNSET_KEY}"},
	})
	e.advanceTick()

	agent.waitForLine("notifications/tools/list_changed")
}

func TestServerReload_anAliasOnlyEdit_renamesTheToolAndNotifiesAgents(t *testing.T) {
	e := newServerReloadEnv(t)
	e.upstream = reconnectHTTPServer(t)
	e.startWithServers("svc")
	agent := openAgent(t, e.srv)

	e.writeServer(config.ServerConfig{
		Name: "svc", Transport: "http", URL: e.upstream.URL,
		Projections: map[string]*config.ProjectionConfig{"ping": {Alias: "check"}},
	})
	e.advanceTick()

	agent.waitForLine("notifications/tools/list_changed")
	if tools := toolsList(t, e.srv); !containsName(tools, "svc__check") || containsName(tools, "svc__ping") {
		t.Errorf("tools = %v, want svc__ping listed as svc__check", toolNames(tools))
	}
	assertCallSuccess(
		assertCallSuccessParams{T: t, Server: e.srv, ServerName: "svc", ToolName: "check", WantSuccess: true},
	)
	if n := e.upstream.Count("initialize"); n != 1 {
		t.Errorf("svc connected %d times, want once: an alias needs no reconnect", n)
	}
}

func TestServerReload_anAliasSavedBeforeThePollerStarts_isAnnouncedByItsFirstPass(t *testing.T) {
	e := newServerReloadEnv(t)
	e.writeServer(config.ServerConfig{Name: "svc", Transport: "http", URL: e.upstream.URL})
	e.connectConfigured()
	agent := openAgent(t, e.srv)

	e.writeServer(config.ServerConfig{
		Name: "svc", Transport: "http", URL: e.upstream.URL,
		Projections: map[string]*config.ProjectionConfig{"ping": {Alias: "check"}},
	})
	e.startPoller()

	agent.waitForLine("notifications/tools/list_changed")
}

func TestServerReload_editedPermissions_appliesWithoutAReconnect(t *testing.T) {
	e := newServerReloadEnv(t)
	e.upstream = mcptest.NewHTTP(t, mcptest.Upstream{Tools: append(pingTools, otherTools...)})
	e.startWithServers("svc")
	before := toolNames(toolsList(t, e.srv))
	agent := openAgent(t, e.srv)

	e.writeServer(config.ServerConfig{
		Name:        "svc",
		Transport:   "http",
		URL:         e.upstream.URL,
		Permissions: &config.PermissionsConfig{Tools: map[string]config.Permission{"PING": "disabled"}},
	})
	e.advanceTick()

	agent.waitForLine("notifications/tools/list_changed")
	tools := toolsList(t, e.srv)
	if containsName(tools, "svc__ping") || !containsName(tools, "svc__pong") {
		t.Errorf("tools = %v, want svc__ping disabled and svc__pong still listed", toolNames(tools))
	}
	if n := e.upstream.Count("initialize"); n != 1 || strings.Contains(e.logs.String(), reconnectedLog) {
		t.Errorf("svc connected %d times, want once: disabling a tool needs no reconnect", n)
	}

	e.writeServer(config.ServerConfig{Name: "svc", Transport: "http", URL: e.upstream.URL})
	e.advanceTick()

	agent.waitForLine("notifications/tools/list_changed")
	if after := toolNames(toolsList(t, e.srv)); !slices.Equal(after, before) {
		t.Errorf("tools = %v after svc__ping was enabled, want it back in its place in %v", after, before)
	}
}
