//go:build test

package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/invoke"
	"github.com/getfusi/mini/internal/testutil"
	"github.com/getfusi/mini/internal/transport"
)

func TestAdoptConn_onAStoppedIncarnation_closesTheConnAndPublishesNothing(t *testing.T) {
	srv := newInternalTestServer(t)
	u := srv.newUpstreamServer(config.ServerConfig{Name: "svc"})
	u.beginStop()
	fake := &transport.FakeConnection{}

	srv.adoptConn(u, fake, transport.ToolList{Tools: []transport.ToolDefinition{{Name: "getData"}}})

	if !fake.Closed {
		t.Error("the connection a stopped incarnation got was left open")
	}
	if got := registeredToolNames(srv); len(got) != 0 {
		t.Errorf("tools after adopting on a stopped incarnation = %v, want none", got)
	}
}

func newInternalTestServer(t *testing.T) *Server {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.ResponseDir = t.TempDir()
	srv := New(Params{Config: cfg, ConfigDir: t.TempDir(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	t.Cleanup(srv.Close)
	return srv
}

func registeredToolNames(srv *Server) []string {
	var names []string
	for _, e := range srv.reg.AllFull() {
		names = append(names, e.FullName)
	}
	slices.Sort(names)
	return names
}

func TestAdoptConn_aStoppedIncarnationLeavesTheRegistryAlone(t *testing.T) {
	oldTools := []transport.ToolDefinition{{Name: "old_tool", InputSchema: json.RawMessage(`{}`)}}
	newTools := []transport.ToolDefinition{{Name: "new_tool", InputSchema: json.RawMessage(`{}`)}}

	t.Run("server removed before the reconnect publishes its tools", func(t *testing.T) {
		srv := newInternalTestServer(t)
		srv.AddConnection(
			context.Background(),
			config.ServerConfig{Name: "svc"},
			&transport.FakeConnection{Tools: oldTools},
		)
		reconnecting := srv.upstreams.snapshot()[0]

		if _, err := srv.removeServerFromAgent("svc"); err != nil {
			t.Fatal(err)
		}
		srv.adoptConn(reconnecting, &transport.FakeConnection{}, transport.ToolList{Tools: newTools})

		if got := registeredToolNames(srv); len(got) != 0 {
			t.Errorf("registry after removal = %v, want empty", got)
		}
	})

	t.Run("server replaced by a newer install", func(t *testing.T) {
		srv := newInternalTestServer(t)
		srv.AddConnection(
			context.Background(),
			config.ServerConfig{Name: "svc"},
			&transport.FakeConnection{Tools: oldTools},
		)
		reconnecting := srv.upstreams.snapshot()[0]

		srv.AddConnection(
			context.Background(),
			config.ServerConfig{Name: "svc"},
			&transport.FakeConnection{Tools: newTools},
		)
		srv.adoptConn(reconnecting, &transport.FakeConnection{}, transport.ToolList{Tools: oldTools})

		if got := registeredToolNames(srv); !slices.Equal(got, []string{"svc.new_tool"}) {
			t.Errorf("registry = %v, want only the newer install's svc.new_tool", got)
		}
	})
}

func TestAdoptConn_aReconnectUsesReloadedAliases(t *testing.T) {
	srv := newInternalTestServer(t)

	tools := []transport.ToolDefinition{{Name: "list_pull_requests", InputSchema: json.RawMessage(`{}`)}}
	proj := map[string]*config.ProjectionConfig{"list_pull_requests": {Alias: "old_alias"}}
	srv.AddConnection(
		context.Background(),
		config.ServerConfig{Name: "gh", Projections: proj},
		&transport.FakeConnection{Tools: tools},
	)

	srv.projections.setServer("gh", map[string]*config.ProjectionConfig{"list_pull_requests": {Alias: "new_alias"}})

	upstreams := srv.upstreams.snapshot()
	if len(upstreams) != 1 {
		t.Fatalf("expected 1 upstream, got %d", len(upstreams))
	}
	srv.adoptConn(upstreams[0], &transport.FakeConnection{}, transport.ToolList{Tools: tools})

	names := map[string]bool{}
	for _, e := range srv.reg.AllFull() {
		names[e.FullName] = true
	}
	if !names["gh.new_alias"] {
		t.Errorf("reconnect should use the reloaded alias, got: %v", names)
	}
	if names["gh.old_alias"] {
		t.Errorf("reconnect should not revert to the install-time alias, got: %v", names)
	}
}

func TestNextBackoffDoublesUpTo64Seconds(t *testing.T) {
	for _, c := range []struct{ in, want time.Duration }{
		{time.Second, 2 * time.Second},
		{32 * time.Second, 64 * time.Second},
		{64 * time.Second, 64 * time.Second},
		{128 * time.Second, 128 * time.Second},
	} {
		if got := nextBackoff(c.in); got != c.want {
			t.Errorf("nextBackoff(%v) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestNeedsReconnect(t *testing.T) {
	unauthorized := fmt.Errorf("http tools/call: status 401: %w", &transport.UnauthorizedError{})
	tests := []struct {
		name          string
		err           error
		wantReconnect bool
	}{
		{
			name: "a connection error", err: &transport.ConnectionError{Err: errors.New("broken pipe")},
			wantReconnect: true,
		},
		{name: "a 401 from an upstream mini calls without a login", err: unauthorized, wantReconnect: true},
		{
			name: "a 401 that a refreshed login did not fix",
			err:  transport.ReauthorizationError("svc", &transport.UnauthorizedError{}),
		},
		{name: "a request the caller's deadline cut short", err: context.DeadlineExceeded},
		{name: "a request the caller cancelled", err: context.Canceled},
		{name: "an RPC error is an answer", err: &transport.RPCError{Code: -32602, Message: "bad args"}},
		{name: "an HTTP status that isn't a connection error", err: errors.New("http tools/call: status 500")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := needsReconnect(tc.err); got != tc.wantReconnect {
				t.Errorf("needsReconnect(%v) = %v, want %v", tc.err, got, tc.wantReconnect)
			}
		})
	}
}

func TestReconnect_afterAFailureARetryCantFix_opensNothing(t *testing.T) {
	srv := newInternalTestServer(t)
	if err := srv.AddConnection(
		t.Context(),
		config.ServerConfig{Name: "svc"},
		&transport.FakeConnection{},
	); err != nil {
		t.Fatal(err)
	}
	u := srv.upstreams.get("svc")
	srv.recordFailure(u, needsLoginStatus{})

	srv.reconnect(u)

	if u.isOpenLoopRunning() {
		t.Error("reconnect started an open loop for svc while it waits for a login")
	}
}

func TestReconnect_toAConfiguredServerThatNowRefusesItsLogin_givesCallsTheLoginRemedy(t *testing.T) {
	srv, fc := newRetryTestServer(t)
	refusing := testutil.Serve(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("WWW-Authenticate", "Bearer")
		w.WriteHeader(http.StatusUnauthorized)
	})
	u := srv.newUpstreamServer(config.ServerConfig{
		Name: "svc", Transport: "http", URL: refusing.URL,
		Auth: &config.AuthConfig{Type: config.AuthTypeOAuth2, ClientID: "c", TokenURL: refusing.URL + "/token"},
	})
	srv.upstreams.swap("svc", u)
	srv.adoptConn(u, &transport.FakeConnection{}, transport.ToolList{Tools: []transport.ToolDefinition{{Name: "ping"}}})

	srv.reconnect(u)
	if err := fc.BlockUntilContext(t.Context(), 1); err != nil {
		t.Fatal("the reconnect never waited out its backoff:", err)
	}
	fc.Advance(time.Second)
	srv.WaitForOpenLoops()

	_, err := srv.lookupTool("svc", "ping")
	var notReady errServerNotReady
	if !errors.As(err, &notReady) || notReady.env.Error != "server_needs_login" {
		t.Errorf(
			"a call after the reconnect was refused = %v, want server_needs_login so the agent can start a login",
			err,
		)
	}
}

func TestRetryOpenAfter_stopsForFailuresARetryCantFix(t *testing.T) {
	srv := newInternalTestServer(t)
	refused := fmt.Errorf("connect to svc: svc: %w", invoke.ErrAgentCommandNotAllowed)

	if srv.retryOpenAfter(srv.newUpstreamServer(config.ServerConfig{Name: "svc"}), refused, time.Second) {
		t.Error("startup retries a command dangerous_allow_runtime_stdio doesn't allow, so it warns forever")
	}
	unset := fmt.Errorf(
		"connect to svc: %w",
		&config.UnsetEnvError{Field: "headers.Authorization", Names: []string{"GITHUB_TOKEN"}},
	)
	if srv.retryOpenAfter(srv.newUpstreamServer(config.ServerConfig{Name: "svc"}), unset, time.Second) {
		t.Error("startup retries a server whose environment variable isn't set, which a retry can't fix")
	}
	if !srv.retryOpenAfter(
		srv.newUpstreamServer(config.ServerConfig{Name: "svc"}),
		errors.New("connection refused"),
		time.Second,
	) {
		t.Error("startup gave up on an ordinary connect failure")
	}
}

func TestRetryOpenAfter_aURLWithCredentials_logsItWithoutThem(t *testing.T) {
	var logs bytes.Buffer
	cfg := config.DefaultConfig()
	cfg.ResponseDir = t.TempDir()
	srv := New(Params{Config: cfg, ConfigDir: t.TempDir(), Logger: slog.New(slog.NewTextHandler(&logs, nil))})
	t.Cleanup(srv.Close)
	failed := fmt.Errorf("connect to svc: %w", &url.Error{
		Op:  "Post",
		URL: "http://demo:***@127.0.0.1:1/mcp?api_key=SECRETKEY",
		Err: errors.New("connection reset"),
	})

	srv.retryOpenAfter(srv.newUpstreamServer(config.ServerConfig{Name: "svc"}), failed, time.Second)

	if got := logs.String(); strings.Contains(got, "SECRETKEY") || strings.Contains(got, "demo:") ||
		!strings.Contains(got, "http://127.0.0.1:1/mcp") {
		t.Fatalf("log = %q, want the URL's scheme, host and path with no query or userinfo", got)
	}
}

func TestHandshakeTimeout_onlyACommandServerNoAgentWaitsForGetsTimeToDownload(t *testing.T) {
	throughOpenLoop := func(srv *Server, sc config.ServerConfig, open openFunc) {
		srv.startWith(sc, open)
		srv.WaitForOpenLoops()
	}
	insideAddServer := func(srv *Server, sc config.ServerConfig, open openFunc) {
		u := srv.newUpstreamServer(sc)
		u.open = open
		if err := srv.openAndReplace(t.Context(), u); err != nil {
			t.Error(err)
		}
	}
	insideAnAgentsCall := func(srv *Server, sc config.ServerConfig, open openFunc) {
		sc.SessionMode = config.SessionModePerSession
		u := srv.newUpstreamServer(sc)
		u.open = open
		session := newSession(srv.clock)
		defer session.Close()
		srv.callPerSession(t.Context(), dispatchParams{Upstream: u, Tool: "ping", Session: session})
	}
	command := config.ServerConfig{Name: "svc", Command: "npx"}
	for name, tc := range map[string]struct {
		connect   func(*Server, config.ServerConfig, openFunc)
		sc        config.ServerConfig
		handshake string
		want      string
	}{
		"command server":                 {connect: throughOpenLoop, sc: command, want: "1m"},
		"its own handshake_timeout wins": {connect: throughOpenLoop, sc: command, handshake: "7s", want: "7s"},
		"URL server keeps the default": {
			connect: throughOpenLoop, sc: config.ServerConfig{Name: "svc", Transport: config.TransportHTTP},
		},
		"per_session dial keeps the default": {connect: insideAnAgentsCall, sc: command},
		"add_server keeps the default":       {connect: insideAddServer, sc: command},
	} {
		t.Run(name, func(t *testing.T) {
			var got string
			tc.sc.HandshakeTimeout = tc.handshake
			open := func(_ context.Context, sc config.ServerConfig, _ string) (transport.Connection, transport.ToolList, error) {
				got = sc.HandshakeTimeout
				return &transport.FakeConnection{}, transport.ToolList{}, nil
			}
			tc.connect(newInternalTestServer(t), tc.sc, open)
			if got != tc.want {
				t.Errorf("opened with handshake_timeout %q, want %q", got, tc.want)
			}
		})
	}
}

func TestOpenUpstream_returnsWhileASilentServerStillFinishesItsInstall(t *testing.T) {
	const probeTimeout, stdinCloseGrace, pastTheKillLimit = 5 * time.Second, 2 * time.Second, time.Hour
	srv, fc := newRetryTestServer(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	opened := openServerThatIgnoresTermination(ctx, t, srv)
	advanceOnceAwaited := func(d time.Duration) {
		if err := fc.BlockUntilContext(t.Context(), 1); err != nil {
			t.Fatal(err)
		}
		fc.Advance(d)
	}

	advanceOnceAwaited(probeTimeout)
	cancel()
	advanceOnceAwaited(stdinCloseGrace)
	testutil.WaitForReceive(t, opened, "the connect to fail without waiting for the server to stop")

	advanceOnceAwaited(pastTheKillLimit)
}

func openServerThatIgnoresTermination(ctx context.Context, t *testing.T, srv *Server) <-chan error {
	t.Helper()
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("needs sh")
	}
	logs, logWriter := io.Pipe()
	srv.logger = slog.New(slog.NewTextHandler(logWriter, &slog.HandlerOptions{Level: slog.LevelDebug}))
	opened := testutil.RunInBackground(func() error {
		defer logWriter.Close()
		_, _, err := srv.openUpstream(ctx, config.ServerConfig{
			Name: "svc", Command: "sh", Args: []string{"-c", "trap '' TERM; echo ready >&2; exec sleep 30"},
			HandshakeTimeout: "0",
		}, "")
		return err
	})
	if _, err := bufio.NewReader(logs).ReadString('\n'); err != nil {
		t.Fatal("the server never ignored SIGTERM:", err)
	}
	logs.Close()
	return opened
}
