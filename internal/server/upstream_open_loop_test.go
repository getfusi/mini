//go:build test

package server_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/getfusi/mini/internal/auth/authtest"
	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/mcptest"
	"github.com/getfusi/mini/internal/server"
	"github.com/getfusi/mini/internal/testutil"
	"github.com/getfusi/mini/internal/transport"
)

type errAfterRegisterConn struct {
	tools []transport.ToolDefinition
	errFn func() error
}

func (c *errAfterRegisterConn) Call(
	ctx context.Context,
	method string,
	params json.RawMessage,
) (json.RawMessage, error) {
	if err := c.errFn(); err != nil {
		return nil, err
	}
	return json.RawMessage(`{"content":[{"type":"text","text":"ok"}]}`), nil
}

func (c *errAfterRegisterConn) ListTools(_ context.Context) (transport.ToolList, error) {
	return transport.ToolList{Tools: c.tools}, nil
}

func (c *errAfterRegisterConn) Close() error { return nil }

func TestReconnect_rpcErrorDoesNotTriggerReconnect(t *testing.T) {
	srv := newTestServer(t, server.Params{})
	errConn := &errAfterRegisterConn{
		tools: []transport.ToolDefinition{
			{Name: "ping", Description: "ping", InputSchema: json.RawMessage(`{}`)},
		},
		errFn: func() error { return &transport.RPCError{Code: -32602, Message: "bad args"} },
	}
	srv.AddConnection(context.Background(), config.ServerConfig{Name: "svc"}, errConn)
	resp := serve(t, srv, callTool("svc__ping", map[string]any{}))
	env := parseEnvelope(t, toolResultText(t, resp))
	if env["error"] == nil {
		t.Errorf("expected ok=false for RPC error, got: %v", env)
	}
	if srv.IsReconnecting("svc") {
		t.Error("RPC error should not trigger reconnect")
	}
}

func fakeConnWithResp(names ...string) *transport.FakeConnection {
	fc := fakeConn(names...)
	fc.Responses["tools/call"] = json.RawMessage(`{"content":[{"type":"text","text":"ok"}]}`)
	return fc
}

func TestReconnect_changedToolSet_noStaleEntries(t *testing.T) {
	srv, ctx := newTestServer(t, server.Params{}), context.Background()
	fakeV1 := fakeConnWithResp("toolA", "toolB")
	srv.AddConnection(ctx, config.ServerConfig{Name: "svc"}, fakeV1)
	serve(t, srv, callTool("config", map[string]any{"action": "remove_server", "server": "svc"}))
	fakeV2 := fakeConnWithResp("toolA")
	srv.AddConnection(ctx, config.ServerConfig{Name: "svc"}, fakeV2)
	t.Run("toolA succeeds", func(t *testing.T) {
		resp := serve(t, srv, callTool("svc__toolA", map[string]any{}))
		if resp["error"] != nil {
			t.Errorf("unexpected error for toolA: %v", resp["error"])
		}
	})
	t.Run("toolB not found", func(t *testing.T) {
		resp := serve(t, srv, callTool("svc__toolB", map[string]any{}))
		requireRPCError(
			requireRPCErrorParams{T: t, Resp: resp, WantCode: transport.CodeInvalidParams, WantSubstr: "not found"},
		)
	})
}

func reconnectHTTPServer(t *testing.T) *mcptest.Server {
	t.Helper()
	return mcptest.NewHTTP(t, mcptest.Upstream{
		Tools: []mcptest.Tool{{Name: "ping"}},
		Methods: map[string]mcptest.Method{"tools/call": func(mcptest.Request) mcptest.Reply {
			return mcptest.Reply{Result: map[string]any{"content": []map[string]any{{"type": "text", "text": "ok"}}}}
		}},
	})
}

type waitForReconnectParams struct {
	T          *testing.T
	FakeClock  *clock.Fake
	Server     *server.Server
	ServerName string
}

func waitForReconnect(params waitForReconnectParams) {
	params.T.Helper()
	reconnected := make(chan struct{})
	params.Server.SetReconnectHook(params.ServerName, func() { close(reconnected) })
	if err := params.FakeClock.BlockUntilContext(params.T.Context(), responseCleanupTimer+1); err != nil {
		params.T.Fatalf("waiting for reconnect timer: %v", err)
	}
	params.FakeClock.Advance(time.Second)
	testutil.WaitForReceive(params.T, reconnected, "the reconnect to complete")
}

func newReconnectSrv(t *testing.T) (*server.Server, *clock.Fake) {
	t.Helper()
	fakeClock := clock.NewFake()
	return newTestServer(t, server.Params{Clock: fakeClock}), fakeClock
}

func makeErrConn(errOnCall *bool) *errAfterRegisterConn {
	return &errAfterRegisterConn{
		tools: []transport.ToolDefinition{
			{Name: "ping", Description: "ping", InputSchema: json.RawMessage(`{}`)},
		},
		errFn: func() error {
			if *errOnCall {
				return &transport.ConnectionError{Err: errors.New("broken pipe: connection reset")}
			}
			return nil
		},
	}
}

type assertCallSuccessParams struct {
	T           *testing.T
	Server      *server.Server
	ServerName  string
	ToolName    string
	WantSuccess bool
}

func assertCallSuccess(params assertCallSuccessParams) {
	params.T.Helper()
	resp := serve(params.T, params.Server, callTool(params.ServerName+"__"+params.ToolName, map[string]any{}))
	result, _ := resp["result"].(map[string]any)
	gotOK := resp["error"] == nil && result != nil && result["isError"] != true
	if gotOK != params.WantSuccess {
		params.T.Errorf("expected success=%v, got: %v", params.WantSuccess, resp)
	}
}

func TestReconnect_successAfterFailure(t *testing.T) {
	httpSrv := reconnectHTTPServer(t)
	defer httpSrv.Close()
	srv, fakeClock := newReconnectSrv(t)
	var errOnCall bool
	srv.AddConnection(context.Background(), config.ServerConfig{
		Name: "svc", Transport: "http", URL: httpSrv.URL,
	}, makeErrConn(&errOnCall))
	errOnCall = true
	assertCallSuccess(
		assertCallSuccessParams{T: t, Server: srv, ServerName: "svc", ToolName: "ping", WantSuccess: false},
	)
	errOnCall = false
	waitForReconnect(waitForReconnectParams{T: t, FakeClock: fakeClock, Server: srv, ServerName: "svc"})
	assertCallSuccess(
		assertCallSuccessParams{T: t, Server: srv, ServerName: "svc", ToolName: "ping", WantSuccess: true},
	)
}

func TestClose_DuringConnErrorReconnect_DoesNotPanic(t *testing.T) {
	// many iterations, to hit a reconnect's WaitGroup Add racing Close's Wait
	for i := range 50 {
		fakeClock := clock.NewFake()
		srv := newTestServer(t, server.Params{Clock: fakeClock})

		release := make(chan struct{})
		slow := &slowErrConn{
			tools: []transport.ToolDefinition{
				{Name: "ping", Description: "ping", InputSchema: json.RawMessage(`{}`)},
			},
			release: release,
		}
		srv.AddConnection(context.Background(), config.ServerConfig{Name: "svc"}, slow)

		var callErr error
		done := make(chan struct{})
		go func() {
			defer close(done)
			resp := serve(t, srv, callTool("svc__ping", map[string]any{}))
			if resp["error"] != nil {
				callErr = fmt.Errorf("rpc error: %v", resp["error"])
			}
			_ = callErr
		}()

		close(release)
		srv.Close()
		<-done

		_ = i
	}
}

type slowErrConn struct {
	tools   []transport.ToolDefinition
	release <-chan struct{}
}

func (c *slowErrConn) Call(ctx context.Context, _ string, _ json.RawMessage) (json.RawMessage, error) {
	select {
	case <-c.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return nil, &transport.ConnectionError{Err: errors.New("transport: connection reset")}
}

func (c *slowErrConn) ListTools(_ context.Context) (transport.ToolList, error) {
	return transport.ToolList{Tools: c.tools}, nil
}

func (c *slowErrConn) Close() error { return nil }

func TestReconnect_finishingAfterItsServerWasRemovedOrReplaced_publishesNothing(t *testing.T) {
	for _, tc := range svcLifecycleChanges {
		t.Run(tc.name, func(t *testing.T) {
			srv, finishHandshake := reconnectHeldInHandshake(t)

			tc.change(t, srv)
			finishHandshake()
			srv.Close() // waits for the reconnect to finish

			assertSvcServes(t, srv, tc.servesAfter...)
		})
	}
}

func reconnectHeldInHandshake(t *testing.T) (srv *server.Server, finishHandshake func()) {
	t.Helper()
	upstream, handshaking, finishHandshake := newGatedMCPServer(t)
	srv, fakeClock := newReconnectSrv(t)
	errOnCall := true
	srv.AddConnection(context.Background(), httpServer("svc", upstream.URL), makeErrConn(&errOnCall))
	assertCallSuccess(assertCallSuccessParams{T: t, Server: srv, ServerName: "svc", ToolName: "ping"})
	if err := fakeClock.BlockUntilContext(t.Context(), responseCleanupTimer+1); err != nil {
		t.Fatalf("waiting for the reconnect's backoff: %v", err)
	}
	fakeClock.Advance(time.Second)
	testutil.WaitForReceive(t, handshaking, "the reconnect to reach the upstream")
	return srv, finishHandshake
}

func TestReconnect_anUpstreamThatStartsRefusingAnonymousCalls_isReconnectedAndNeedsALogin(t *testing.T) {
	up, refuse := upstreamThatCanStartRefusing(t)
	configDir := t.TempDir()
	fakeClock := clock.NewFake()
	srv := newTestServer(t, server.Params{ConfigDir: configDir, Clock: fakeClock})
	srv.ConnectUpstreams([]config.ServerConfig{{Name: "svc", Transport: "http", URL: up.URL}})
	srv.WaitForStartupConnects()
	assertCallSuccess(
		assertCallSuccessParams{T: t, Server: srv, ServerName: "svc", ToolName: "ping", WantSuccess: true},
	)
	refuse.Store(true)

	requireToolError(t, serve(t, srv, callTool("svc__ping", map[string]any{})), "")
	if !srv.IsReconnecting("svc") {
		t.Fatal("a 401 from an upstream that accepted anonymous calls did not reconnect it")
	}
	if err := fakeClock.BlockUntilContext(t.Context(), responseCleanupTimer+1); err != nil {
		t.Fatalf("waiting for the reconnect's backoff: %v", err)
	}
	fakeClock.Advance(time.Second)
	srv.WaitForStartupConnects()

	requireToolError(t, serve(t, srv, callTool("svc__ping", map[string]any{})), "server_needs_auth")
	if !config.IsOAuthDetected(configDir, "svc") {
		t.Error("the reconnect did not record that svc now needs a login")
	}
}

func upstreamThatCanStartRefusing(t *testing.T) (*mcptest.Server, *atomic.Bool) {
	t.Helper()
	refuse := new(atomic.Bool)
	up := mcptest.NewHTTP(t, mcptest.Upstream{
		Tools: pingTools, Methods: pongMethods,
		Authorize: func(mcptest.Request) bool { return !refuse.Load() },
	})
	return up, refuse
}

func TestReconnect_reauthErrorDoesNotStartReconnect(t *testing.T) {
	srv := newTestServer(t, server.Params{})
	reauthErr := transport.ReauthorizationError("svc", &transport.UnauthorizedError{WWWAuthenticate: "Bearer"})
	errConn := &errAfterRegisterConn{
		tools: []transport.ToolDefinition{
			{Name: "ping", Description: "ping", InputSchema: json.RawMessage(`{}`)},
		},
		errFn: func() error { return reauthErr },
	}
	srv.AddConnection(context.Background(), config.ServerConfig{Name: "svc"}, errConn)
	serve(t, srv, callTool("svc__ping", map[string]any{}))
	if srv.IsReconnecting("svc") {
		t.Error("ErrReauthRequired should not trigger reconnect")
	}
}

func TestReconnect_transientTokenRefreshKeepsLoop(t *testing.T) {
	var tokenHits atomic.Int32
	tokenSrv := testutil.Serve(t, func(w http.ResponseWriter, r *http.Request) {
		tokenHits.Add(1)
		http.Error(w, "service unavailable", http.StatusServiceUnavailable)
	})

	mcpSrv := testutil.Serve(t, func(w http.ResponseWriter, r *http.Request) {
		if serveOAuthMetadata(w, r) {
			return
		}
		w.Header().Set("WWW-Authenticate", "Bearer")
		w.WriteHeader(http.StatusUnauthorized)
	})

	configDir := t.TempDir()
	fakeClock := clock.NewFake()
	srv := newTestServer(t, server.Params{ConfigDir: configDir, Clock: fakeClock})
	defer srv.Close()

	sc := config.ServerConfig{
		Name: "svc", Transport: "http", URL: mcpSrv.URL,
		Auth: &config.AuthConfig{Type: "oauth2", Issuer: mcpSrv.URL, ClientID: "c", TokenURL: tokenSrv.URL},
	}
	tok := &oauth2.Token{AccessToken: "old-access", RefreshToken: "old-refresh"}
	authtest.SaveToken(t, authtest.TokenFile{ConfigDir: configDir, ServerName: "svc", Server: sc, Token: tok})

	var errOnCall bool
	srv.AddConnection(context.Background(), sc, makeErrConn(&errOnCall))

	errOnCall = true
	assertCallSuccess(
		assertCallSuccessParams{T: t, Server: srv, ServerName: "svc", ToolName: "ping", WantSuccess: false},
	)

	if err := fakeClock.BlockUntilContext(t.Context(), responseCleanupTimer+1); err != nil {
		t.Fatalf("waiting for first reconnect timer: %v", err)
	}
	fakeClock.Advance(time.Second)

	loopCtx, loopCancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer loopCancel()
	if err := fakeClock.BlockUntilContext(loopCtx, responseCleanupTimer+1); err != nil {
		t.Fatalf("reconnect loop stopped after transient token refresh failure: %v", err)
	}
	if !srv.IsReconnecting("svc") {
		t.Error("expected IsReconnecting=true after transient token refresh failure")
	}
	if hits := tokenHits.Load(); hits < 1 {
		t.Errorf("tokenHits = %d, want >= 1 (refresh path must have run)", hits)
	}
}

func TestReconnect_reauthDialFailureStopsLoop(t *testing.T) {
	authSrv := testutil.Serve(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("WWW-Authenticate", "Bearer")
		w.WriteHeader(http.StatusUnauthorized)
	})

	configDir := t.TempDir()
	fakeClock := clock.NewFake()
	srv := newTestServer(t, server.Params{ConfigDir: configDir, Clock: fakeClock})
	defer srv.Close()

	var errOnCall bool
	srv.AddConnection(context.Background(), config.ServerConfig{
		Name: "svc", Transport: "http", URL: authSrv.URL,
		Auth: &config.AuthConfig{Type: "oauth2", ClientID: "c", TokenURL: authSrv.URL + "/token"},
	}, makeErrConn(&errOnCall))

	errOnCall = true
	assertCallSuccess(
		assertCallSuccessParams{T: t, Server: srv, ServerName: "svc", ToolName: "ping", WantSuccess: false},
	)

	stopped := make(chan struct{})
	go func() {
		for srv.IsReconnecting("svc") {
			runtime.Gosched()
		}
		close(stopped)
	}()

	if err := fakeClock.BlockUntilContext(t.Context(), responseCleanupTimer+1); err != nil {
		t.Fatalf("waiting for reconnect timer: %v", err)
	}
	fakeClock.Advance(time.Second)

	testutil.WaitForReceive(t, stopped, "the reconnect loop to stop after ErrReauthRequired")
}
