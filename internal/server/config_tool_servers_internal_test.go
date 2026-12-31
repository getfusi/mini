//go:build test

package server

import (
	"context"
	"encoding/json"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/getfusi/mini/internal/auth"
	"github.com/getfusi/mini/internal/auth/authtest"
	"github.com/getfusi/mini/internal/auth/provider"
	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
	"github.com/getfusi/mini/internal/testutil"
	"github.com/getfusi/mini/internal/transport"
)

func TestRemoveServerFromAgent_duringBackoff_endsTheRetryBeforeReturning(t *testing.T) {
	srv, fc := newRetryTestServer(t)
	retrying := startRetrying(t, srv, fc)

	if _, err := srv.removeServerFromAgent("svc"); err != nil {
		t.Fatal(err)
	}

	if retrying.isOpenLoopRunning() {
		t.Error("remove_server returned while svc still retries its connect")
	}
}

func TestRemoveServerFromAgent_anAddOfTheNameWaitsUntilTheRemoveFinishes(t *testing.T) {
	srv := newInternalTestServer(t)
	srv.cfg.DangerousAllowPrivateURLs = true
	configtest.WriteServer(t, srv.configDir, config.ServerConfig{
		Name:      "svc",
		Transport: "http",
		URL:       "http://127.0.0.1:1/mcp",
	})
	resume := pauseDetaching(t, srv)
	removed := make(chan struct{})
	go func() { defer close(removed); _, _ = srv.removeServerFromAgent("svc") }() // the outcome checked is the add's
	waitUntil(t, "the remove holds svc", func() bool { return srv.NameLockHeld("svc") })

	added := make(chan struct{})
	go func() {
		defer close(added)
		_, _ = srv.addServerFromAgent(context.Background(), agentServerRequest{config: &config.ServerConfig{
			Name:      "svc",
			Transport: "http",
			URL:       "http://127.0.0.1:1/mcp",
		}}) // fails to connect either way
	}()
	waitUntil(
		t,
		"the add waits for svc or finishes",
		func() bool { return srv.NameLockCallers("svc") == 2 || isClosed(added) },
	)
	addFinishedMidRemove := isClosed(added)
	resume()
	<-removed
	<-added

	if addFinishedMidRemove {
		t.Error("add_server of svc ran while remove_server of svc was still in progress")
	}
}

func TestRemoveServerFromAgent_aSetProjectionOfTheNameWaitsUntilTheRemoveFinishes(t *testing.T) {
	srv := newInternalTestServer(t)
	configtest.WriteServer(t, srv.configDir, config.ServerConfig{Name: "svc", Command: "run"})
	resume := pauseDetaching(t, srv)
	removed := make(chan struct{})
	go func() { defer close(removed); _, _ = srv.removeServerFromAgent("svc") }()
	waitUntil(t, "the remove holds svc", func() bool { return srv.NameLockHeld("svc") })

	set := make(chan error, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, err := srv.handleConfigure(t.Context(), json.RawMessage(
			`{"action":"update_config","server":"svc","tools":{"ping":{"projection":{"alias":"check"}}}}`,
		), newSession(srv.clock))
		set <- err
	}()
	waitUntil(
		t,
		"update_config waits for svc or finishes",
		func() bool { return srv.NameLockCallers("svc") == 2 || isClosed(done) },
	)
	setFinishedMidRemove := isClosed(done)
	resume()
	<-removed
	<-done

	if setFinishedMidRemove {
		t.Error("update_config of svc ran while remove_server of svc was still in progress")
	}
	if err := <-set; err == nil {
		t.Error("update_config of a removed svc succeeded, want an error: the file is gone")
	}
	if srv.projections.has("svc") {
		t.Errorf("svc has live rules %v after its remove", srv.projections.snapshot("svc"))
	}
}

func TestAddServerFromAgent_aTokenRefreshForTheNamesEarlierServerLeavesNoToken(t *testing.T) {
	echomcp := testutil.Binary(t, "ECHOMCP_BIN")
	srv := newInternalTestServer(t)
	srv.cfg.DangerousAllowRuntimeStdio = true
	finishRefresh, refreshed := startTokenRefresh(t, srv)

	resume := pauseDetaching(t, srv)
	added := make(chan error, 1)
	go func() {
		_, err := srv.addServerFromAgent(
			context.Background(),
			agentServerRequest{config: &config.ServerConfig{Name: "svc", Command: echomcp}},
		)
		added <- err
	}()
	waitUntil(t, "the add holds svc", func() bool { return srv.NameLockHeld("svc") })
	finishRefresh()
	testutil.WaitForReceive(t, refreshed, "the refresh to save its token")
	resume()

	if err := <-added; err != nil {
		t.Fatal(err)
	}
	if _, err := auth.LoadLogin(srv.configDir, "svc"); !auth.IsNotFound(err) {
		t.Errorf(
			"token after add_server: %v, want none: the earlier svc's refresh saved it after the add cleared it",
			err,
		)
	}
}

func waitUntil(t *testing.T, what string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting until %s", what)
		}
		runtime.Gosched()
	}
}

func TestRollBackAdd_reportsAServerItCouldNotRemove(t *testing.T) {
	srv := newInternalTestServer(t)

	want := "svc is still saved, so mini will keep trying to connect it; remove it with remove_server"
	if err := srv.rollBackAdd("svc"); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("rollBackAdd = %v, want %q", err, want)
	}
}

func TestRemoveServerFromAgent_reportsAServerItCouldNotRemove(t *testing.T) {
	srv := newInternalTestServer(t)
	undeletable := filepath.Join(config.ServerPath(srv.configDir, "svc"), "keep")
	testutil.WriteFile(t, undeletable, "")

	_, err := srv.removeServerFromAgent("svc")

	want := "svc is still saved, so mini will connect it again; try remove_server again"
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("removeServerFromAgent = %v, want %q", err, want)
	}
}

func TestRemoveServerFromAgent_aTokenRefreshFinishingMidRemoveLeavesNoToken(t *testing.T) {
	srv := newInternalTestServer(t)
	configtest.WriteServer(t, srv.configDir, config.ServerConfig{
		Name:      "svc",
		Transport: "http",
		URL:       "http://127.0.0.1:1/mcp",
	})
	finishRefresh, refreshed := startTokenRefresh(t, srv)

	resume := pauseDetaching(t, srv)
	removed := make(chan struct{})
	go func() { defer close(removed); _, _ = srv.removeServerFromAgent("svc") }()
	waitUntil(t, "the remove holds svc", func() bool { return srv.NameLockHeld("svc") })
	finishRefresh()
	testutil.WaitForReceive(t, refreshed, "the refresh to save its token")
	resume()
	<-removed

	if _, err := auth.LoadLogin(srv.configDir, "svc"); !auth.IsNotFound(err) {
		t.Errorf("token after remove_server: %v, want none: a refresh that finished mid-remove saved it back", err)
	}
}

// pauseDetaching holds an add or a remove at its first step, detaching the name, which takes logins.mu.
func pauseDetaching(t *testing.T, srv *Server) (resume func()) {
	t.Helper()
	srv.logins.mu.Lock()
	resume = sync.OnceFunc(srv.logins.mu.Unlock)
	t.Cleanup(resume) // closing the server needs logins.mu, even when the test stops early
	return resume
}

// startTokenRefresh returns once the refresh waits on the token endpoint, where it stays until finish.
func startTokenRefresh(t *testing.T, srv *Server) (finish func(), refreshed <-chan struct{}) {
	t.Helper()
	login, refreshReached, finish := expiredLoginProvider(t, srv)
	done := make(chan struct{})
	go func() { defer close(done); _, _ = login.Authorization(context.Background()) }() // the refresh's outcome is read from disk
	testutil.WaitForReceive(t, refreshReached, "the token refresh to reach the endpoint")
	return finish, done
}

func expiredLoginProvider(
	t *testing.T,
	srv *Server,
) (login transport.AuthorizationProvider, refreshReached <-chan struct{}, finish func()) {
	t.Helper()
	epoch := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	endpoint, refreshReached, finish := gatedTokenEndpoint(t)
	sc := config.ServerConfig{
		Name: "svc",
		URL:  endpoint + "/mcp",
		Auth: &config.AuthConfig{
			Type:     config.AuthTypeOAuth2,
			Issuer:   endpoint,
			ClientID: "c",
			TokenURL: endpoint + "/token",
		},
	}
	authtest.SaveToken(t, authtest.TokenFile{
		ConfigDir: srv.configDir, ServerName: "svc", Server: sc,
		Token: &oauth2.Token{AccessToken: "old", RefreshToken: "r", Expiry: epoch.Add(-time.Second)},
	})
	login, err := srv.providerRegistry.GetOrCreate(provider.Params{
		AuthConfig: sc.Auth,
		ConfigDir:  srv.configDir,
		ServerName: "svc",
		ServerURL:  sc.URL,
		Clock:      clock.NewFakeAt(epoch),
	})
	if err != nil {
		t.Fatal(err)
	}
	return login, refreshReached, finish
}

func gatedTokenEndpoint(t *testing.T) (url string, reached <-chan struct{}, finish func()) {
	t.Helper()
	endpoint := authtest.NewTokenServer(t)
	reached, finish = endpoint.HoldNextRequest()
	t.Cleanup(finish)
	return endpoint.Srv.URL, reached, finish
}

func TestAgentServerConfig_onlyAnHTTPServerAtACatalogAddressIsTrusted(t *testing.T) {
	const listed = "https://mcp.notion.com/mcp"
	for _, tc := range []struct {
		name  string
		added config.ServerConfig
		want  bool
	}{
		{"catalog address in another spelling", config.ServerConfig{URL: "HTTPS://MCP.Notion.com:443/mcp"}, true},
		{"address that only lowercases to the catalog's", config.ServerConfig{URL: "https://mcp.not\u0130on.com/mcp"}, false},
		{"catalog address", config.ServerConfig{URL: listed}, true},
		{"another address", config.ServerConfig{URL: "https://mcp.notion.com.evil.example/mcp"}, false},
		{"catalog address with the stdio transport", config.ServerConfig{Transport: "stdio", URL: listed}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := newInternalTestServer(t)
			srv.cfg.DangerousAllowRuntimeStdio = true
			sc, err := srv.agentServerConfig(agentServerRequest{name: "svc", config: &tc.added})
			if err != nil {
				t.Fatal(err)
			}
			if trusted := !sc.AgentAdded; trusted != tc.want {
				t.Errorf("trusted = %v, want %v", trusted, tc.want)
			}
			if tc.want && sc.URL != listed {
				t.Errorf("url = %q, want the catalog's %q", sc.URL, listed)
			}
		})
	}
}

func TestExplainFailedAdd_theCommandAddsTheURLThatWasRefused(t *testing.T) {
	refused := &transport.UnauthorizedError{WWWAuthenticate: "Bearer"}
	const placeholder = "URL. Replace URL with the user's whole URL, quoted for the shell; mini left part of it out here."
	for _, tc := range []struct{ name, url, want string }{
		{"a plain URL", "https://mcp.example.com/mcp", "https://mcp.example.com/mcp"},
		{"shell syntax", "https://mcp.example.com/$HOME;reboot", "'https://mcp.example.com/$HOME;reboot'"},
		{"shell syntax at the end", "https://mcp.example.com/mcp;", "'https://mcp.example.com/mcp;'"},
		{"an IPv6 host, whose brackets zsh expands", "https://[2001:db8::1]/mcp", "'https://[2001:db8::1]/mcp'"},
		{"an IPv6 host alone", "https://[2001:db8::1]", "'https://[2001:db8::1]'"},
		{"a query", "https://mcp.example.com/mcp?read_only=true&project_ref=abc", placeholder},
		{"a user", "https://user:synthetic-secret@mcp.example.com/mcp", placeholder},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := explainFailedAdd(config.ServerConfig{Name: "svc", URL: tc.url, AgentAdded: true}, refused)

			_, command, _ := strings.Cut(transport.RedactedError(err).Error(), "mini add svc --url ")
			if command != tc.want {
				t.Errorf("command ends %q, want %q", command, tc.want)
			}
		})
	}
}

func TestExplainFailedAdd_onACatalogServersHost_namesTheCatalogsURL(t *testing.T) {
	nearMiss := config.ServerConfig{Name: "jira", URL: "https://mcp.atlassian.com/v1/mcp", AgentAdded: true}

	err := explainFailedAdd(nearMiss, &transport.UnauthorizedError{WWWAuthenticate: "Bearer"})

	testutil.ErrorContains(t, err, "call add_server again with https://mcp.atlassian.com/v2/mcp")
}

func TestCheckBeforeLoginNote_hidesTheURLsKey(t *testing.T) {
	sc := config.ServerConfig{
		Name: "svc", URL: "https://user:synthetic-secret@mcp.example.com/mcp?key=synthetic-secret",
	}

	note := checkBeforeLoginNote(sc, "https://as.example.com/authorize")

	want := "the server's address, https://mcp.example.com/mcp, and the site they'll sign in at, as.example.com. "
	if !strings.Contains(note, want) || strings.Contains(note, "synthetic-secret") {
		t.Errorf("note = %q, want it to say %q and no key", note, want)
	}
}

func TestCheckBeforeLoginNote_onACatalogServersHost_givesTheCatalogsURL(t *testing.T) {
	note := checkBeforeLoginNote(config.ServerConfig{Name: "svc", URL: "https://mcp.atlassian.com/v1/mcp"}, "")

	want := "another URL on this host, https://mcp.atlassian.com/v2/mcp. If that's the server the user wants, remove svc"
	if !strings.Contains(note, want) {
		t.Errorf("note = %q, want it to say %q", note, want)
	}
}

func TestSaveAndConnect_aServerThatNeedsATokenIsLeftForTheUserToAdd(t *testing.T) {
	srv := newInternalTestServer(t)

	err := srv.saveAndConnect(t.Context(), config.ServerConfig{
		Name: "github", Transport: "http", URL: "https://api.githubcopilot.com/mcp/?key=synthetic-secret",
		// With OAuth and no saved login, connecting fails before mini sends anything, so the test stays offline.
		Auth: &config.AuthConfig{Type: config.AuthTypeOAuth2},
	})

	testutil.ErrorContains(t, err, "mini add github --url URL. Replace URL with the user's whole URL")
	testutil.ErrorContains(t, err, "Never ask for the token in chat")
	if strings.Contains(err.Error(), "synthetic-secret") {
		t.Errorf("add_server error = %q, want it without the URL's query", err)
	}
}

func TestSaveAndConnect_anAgentsURLOnAHostWithBundledOAuthIsKeptForItsLogin(t *testing.T) {
	srv := newInternalTestServer(t)

	err := srv.saveAndConnect(t.Context(), config.ServerConfig{
		// Atlassian's bundled OAuth makes connecting fail before mini sends anything, so the test stays offline.
		Name: "jira", Transport: "http", URL: "https://mcp.atlassian.com/v1/mcp", AgentAdded: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	if u := srv.upstreams.get("jira"); u == nil || !u.needsLogin() {
		t.Error("jira isn't waiting for a login")
	}
	saved, err := config.LoadServer(srv.configDir, "jira")
	if err != nil || !saved.AgentAdded || !saved.UsesOAuthLogin() {
		t.Errorf("saved jira = %+v (%v), want it agent-added with Atlassian's login", saved, err)
	}
}
