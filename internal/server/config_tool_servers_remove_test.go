//go:build test

package server_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"golang.org/x/oauth2"

	"github.com/getfusi/mini/internal/auth"
	"github.com/getfusi/mini/internal/auth/authtest"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
	"github.com/getfusi/mini/internal/mcptest"
	"github.com/getfusi/mini/internal/server"
	"github.com/getfusi/mini/internal/testutil"
	"github.com/getfusi/mini/internal/transport"
)

func TestAddRemoveSameServer_ToolsDoNotLeak(t *testing.T) {
	srv := newTestServer(t, server.Params{})
	defer srv.Close()
	ctx := context.Background()

	fake := fakeConn("secret_tool")
	if err := srv.AddConnection(ctx, config.ServerConfig{Name: "tempserver"}, fake); err != nil {
		t.Fatal(err)
	}

	resp := serve(t, srv, rpc("tools/list", nil))
	if !strings.Contains(toolListJSON(t, resp), "tempserver__secret_tool") {
		t.Fatal("expected secret_tool to be listed after add")
	}

	serve(t, srv, callTool("config", map[string]any{
		"action": "remove_server",
		"server": "tempserver",
	}))

	resp = serve(t, srv, rpc("tools/list", nil))
	if strings.Contains(toolListJSON(t, resp), "tempserver") {
		t.Errorf("tempserver tools still visible after remove_server")
	}

	resp = serve(t, srv, callTool("tempserver__secret_tool", map[string]any{}))
	requireRPCError(
		requireRPCErrorParams{T: t, Resp: resp, WantCode: transport.CodeInvalidParams, WantSubstr: "not found"},
	)
}

func TestRemoveServer_ReAddedServer_HasNoOldProjections(t *testing.T) {
	srv := newTestServer(t, server.Params{})
	defer srv.Close()
	ctx := context.Background()
	writeTestServerConfig(t, srv, config.ServerConfig{Name: "svc"})

	fake := fakeConn("search")
	if err := srv.AddConnection(ctx, config.ServerConfig{Name: "svc"}, fake); err != nil {
		t.Fatal(err)
	}

	resp := serve(t, srv, callTool("config", map[string]any{
		"action": "update_config",
		"server": "svc",
		"tools": map[string]any{
			"search": map[string]any{"projection": map[string]any{"text_limits": map[string]any{"text": 10}}},
		},
	}))
	if !strings.Contains(toolResultText(t, resp), `"ok":true`) {
		t.Fatalf("update_config failed: %v", resp)
	}

	resp = serve(t, srv, callTool("config", map[string]any{"action": "status"}))
	statusText := toolResultText(t, resp)
	if !strings.Contains(statusText, "svc") {
		t.Fatalf("expected svc in status after add: %s", statusText)
	}

	serve(t, srv, callTool("config", map[string]any{
		"action": "remove_server",
		"server": "svc",
	}))

	large := &transport.FakeConnection{
		Tools: []transport.ToolDefinition{
			{Name: "search", Description: "search", InputSchema: json.RawMessage(`{"type":"object"}`)},
		},
		Responses: map[string]json.RawMessage{
			"tools/call": json.RawMessage(`{"content":[{"type":"text","text":"` + strings.Repeat("x", 200) + `"}]}`),
		},
	}
	if err := srv.AddConnection(ctx, config.ServerConfig{Name: "svc"}, large); err != nil {
		t.Fatal(err)
	}

	resp = serve(t, srv, callTool("svc__search", map[string]any{}))
	text := toolResultText(t, resp)
	if !strings.Contains(text, strings.Repeat("x", 200)) {
		t.Errorf("stale projection still active after server removal and re-add: %s", text)
	}
}

func TestConfigRemoveServer_duringAnAddOfTheSameName_leavesSavedEqualToLive(t *testing.T) {
	e := newConfigToolEnv(t)
	slow, inHandshake, finishHandshake := newGatedMCPServer(t)
	addDone := make(chan struct{})
	go func() {
		defer close(addDone)
		e.addServer(map[string]any{"name": "svc", "transport": "http", "url": slow.URL})
	}()
	<-inHandshake
	removeDone := make(chan struct{})
	go func() {
		defer close(removeDone)
		e.removeServer("svc")
	}()
	e.waitUntilQueuedOrDone("svc", removeDone)

	finishHandshake()
	<-addDone
	<-removeDone

	if saved, live := e.isSaved("svc"), e.srv.ToolCount("svc") > 0; saved || live {
		t.Errorf("saved=%v live=%v, want the remove to run after the add and leave neither", saved, live)
	}
}

func TestConfigAddAndRemoveServer_racingOnOneName_alwaysLeaveSavedEqualToLive(t *testing.T) {
	upstream := mcptest.NewHTTP(t, mcptest.Upstream{Tools: pingTools})
	for i := range 30 {
		e := newConfigToolEnv(t)
		added := make(chan struct{})
		var wg sync.WaitGroup
		wg.Go(func() {
			defer close(added)
			e.addServer(map[string]any{"name": "svc", "transport": "http", "url": upstream.URL})
		})
		wg.Go(func() {
			for e.srv.ToolCount("svc") == 0 && !isClosed(added) {
				runtime.Gosched()
			}
			e.removeServer("svc")
		})
		wg.Wait()

		if saved, live := e.isSaved("svc"), e.srv.ToolCount("svc") > 0; saved != live {
			t.Fatalf("iteration %d: saved=%v live=%v after both calls returned", i, saved, live)
		}
	}
}

func TestConfigRemoveServer(t *testing.T) {
	t.Run("deletes the server file and disconnects", func(t *testing.T) {
		e := newConfigToolEnv(t)
		if text, failed := e.addServer(
			map[string]any{
				"name":      "svc",
				"transport": "http",
				"url":       mcptest.NewHTTP(t, mcptest.Upstream{Tools: pingTools}).URL,
			},
		); failed {
			t.Fatalf("add_server: %s", text)
		}

		if text, failed := e.removeServer("svc"); failed {
			t.Fatalf("remove_server: %s", text)
		}

		e.assertNotSaved("svc")
		if e.srv.ToolCount("svc") != 0 {
			t.Error("svc still connected after remove_server")
		}
	})
	t.Run("a server saved again under the name never gets the removed server's login", func(t *testing.T) {
		for _, sameURL := range []bool{true, false} {
			e := newConfigToolEnv(t)
			var oldTokenSent atomic.Int64
			ping := pingHandler()
			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") == "Bearer old-token" {
					oldTokenSent.Add(1)
				}
				ping.ServeHTTP(w, r)
			})
			removed := httptest.NewServer(handler)
			t.Cleanup(removed.Close)
			authtest.SaveToken(t, authtest.TokenFile{
				ConfigDir:  e.dir,
				ServerName: "svc",
				Server:     userOAuthServer("svc", removed.URL),
				Token:      &oauth2.Token{AccessToken: "old-token"},
			})
			if err := e.connectUserOAuthServer("svc", removed.URL); err != nil || oldTokenSent.Load() == 0 {
				t.Fatalf("precondition: the removed server never used its login: %v", err)
			}
			if text, failed := e.removeServer("svc"); failed {
				t.Fatalf("remove_server: %s", text)
			}
			oldTokenSent.Store(0)
			nextURL := removed.URL
			if !sameURL {
				next := httptest.NewServer(handler)
				t.Cleanup(next.Close)
				nextURL = next.URL
			}

			err := e.connectUserOAuthServer("svc", nextURL)

			if oldTokenSent.Load() != 0 {
				t.Errorf("same URL %v: the new server sent the removed server's token", sameURL)
			}
			if err != nil && strings.Contains(err.Error(), "OAuth configuration changed") {
				t.Errorf("same URL %v: the removed server still holds the name's login: %v", sameURL, err)
			}
		}
	})
	t.Run("disconnects a server with no config file", func(t *testing.T) {
		e := newConfigToolEnv(t)
		if err := e.srv.AddConnection(t.Context(), config.ServerConfig{Name: "svc"}, fakeConn("ping")); err != nil {
			t.Fatal(err)
		}

		if text, failed := e.removeServer("svc"); failed {
			t.Fatalf("remove_server: %s", text)
		}

		if e.srv.ToolCount("svc") != 0 {
			t.Error("svc still connected after remove_server")
		}
	})
}

func TestConfigureRemoveServerRequiresName(t *testing.T) {
	srv := newTestServer(t, server.Params{})
	resp := serve(t, srv, callTool("config", map[string]any{
		"action": "remove_server",
	}))
	assertIsErrorResult(t, resp)
}

func TestConfigureRemoveServer_clearsDiscover(t *testing.T) {
	srv := newTestServer(t, server.Params{})
	addEdgeConn(
		addConnectionParams{T: t, Server: srv, Config: config.ServerConfig{Name: "svc"}, Connection: fakeConn("ping")},
	)
	if srv.ToolCount("svc") != 1 {
		t.Fatalf("expected 1 tool before remove")
	}
	assertRemoveOk(t, srv, "svc")

	discoverText := toolListJSON(t, serve(t, srv, rpc("tools/list", nil)))
	if strings.Contains(discoverText, "ping") {
		t.Errorf("removed server's tools should not appear in discover, got: %s", discoverText)
	}
}

func TestConfigRemoveServer_whileATokenRefreshIsHeld_returnsAndLeavesNoToken(t *testing.T) {
	refresh := newHeldStep(t)
	e := newOAuthEnv(t, func(loginToken string) *mcptest.Server { return fakeOAuthMCPServer(t, loginToken, pingTools) })
	holdNextTokenRequest(t, e.tokens, refresh)
	e.saveToken("stale")
	e.srv.ConnectUpstreams([]config.ServerConfig{e.serverConfig()})
	refresh.awaitReached("the upstream's 401 to start a token refresh")

	assertRemoveOk(t, e.srv, "svc")
	refresh.release()

	e.assertNoTokenOrTools()
}

func TestConfigRemoveServer_nameInAnotherCase_removesEverythingUnderTheSavedName(t *testing.T) {
	t.Run("a server added as GitHub and removed as GitHub", func(t *testing.T) {
		e := newConfigToolEnv(t)
		upstream := mcptest.NewHTTP(t, mcptest.Upstream{Tools: pingTools})
		if text, failed := e.addServer(
			map[string]any{"name": "GitHub", "transport": "http", "url": upstream.URL},
		); failed {
			t.Fatalf("add_server: %s", text)
		}
		e.setServerProjection("GitHub", "ping")

		if text, failed := e.removeServer("GitHub"); failed {
			t.Fatalf("remove_server: %s", text)
		}

		e.assertGone("github")
	})

	t.Run("a server connected as GitHub and removed as github", func(t *testing.T) {
		e := newConfigToolEnv(t)
		configtest.WriteServer(t, e.dir, config.ServerConfig{Name: "GitHub", Command: "run"})
		e.connectFake("GitHub")
		e.setServerProjection("GitHub", "ping")

		if text, failed := e.removeServer("github"); failed {
			t.Fatalf("remove_server: %s", text)
		}

		e.assertGone("GitHub")
	})
}

func (e configToolEnv) assertGone(savedName string) {
	e.t.Helper()
	if tools := toolListJSON(e.t, serve(e.t, e.srv, rpc("tools/list", nil))); strings.Contains(tools, savedName+"__") {
		e.t.Errorf("tools/list = %s, want no %s tools after remove_server", tools, savedName)
	}
	if e.srv.LiveProjection(savedName, "ping") != nil {
		e.t.Errorf("%s's projection is still live after remove_server", savedName)
	}
	if e.isSaved(savedName) {
		e.t.Errorf("servers/%s.yaml is still saved", savedName)
	}
}

func TestConfigAddServer_removedWhileItsLoginIsOpen_leavesNothing(t *testing.T) {
	upstream := newLoginUpstream(t, func() {})
	e := newCatalogLoginEnv(t, upstream)
	authURL, _ := e.add("svc", upstream)["url"].(string)

	assertRemoveOk(t, e.srv, "svc")
	authtest.CompleteAuthorization(t, authURL, "test-code")
	e.srv.WaitForLogins()

	e.assertSvcGone()
}

func TestConfigAddServer_removedWhileItsLoginStarts_leavesNoLogin(t *testing.T) {
	metadata := newHeldStep(t)
	upstream := newLoginUpstream(t, metadata.hold)
	e := newCatalogLoginEnv(t, upstream)
	added := testutil.RunInBackground(func() error { e.add("svc", upstream); return nil })
	metadata.awaitReached("the login to read the server's metadata")
	removeDone := make(chan struct{})
	go func() { defer close(removeDone); e.removeServer("svc") }()
	e.waitUntilQueuedOrDone("svc", removeDone)

	metadata.release()
	testutil.WaitForReceive(t, added, "add_server to return")
	testutil.WaitForReceive(t, removeDone, "remove_server to return")
	e.srv.WaitForLogins() // a login left open would wait here for its browser

	e.assertSvcGone()
}

func (e *catalogLoginEnv) assertSvcGone() {
	e.t.Helper()
	e.assertNotSaved("svc")
	assertNoFile(e.t, "svc's token", auth.TokenPath(e.dir, "svc"))
	assertSvcServes(e.t, e.srv)
}
