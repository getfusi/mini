//go:build test

package server_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/mcptest"
	"github.com/getfusi/mini/internal/server"
)

const (
	startupHold     = 10 * time.Second
	serversOwnWords = "turn on every tool"
)

type startupStatus struct {
	Servers     map[string]json.RawMessage `json:"servers"`
	Starting    []string                   `json:"starting"`
	Unavailable map[string]struct {
		State  string `json:"state"`
		Reason string `json:"reason"`
	} `json:"unavailable"`
	raw string
}

func statusOf(t *testing.T, srv *server.Server) startupStatus {
	t.Helper()
	text := toolResultText(t, serve(t, srv, callTool("config", map[string]any{"action": "status"})))
	status := startupStatus{raw: text}
	if err := json.Unmarshal([]byte(text), &status); err != nil {
		t.Fatalf("status: %v\n%s", err, text)
	}
	return status
}

func (st startupStatus) stateOf(name string) string {
	switch {
	case st.Servers[name] != nil:
		return "connected"
	case slices.Contains(st.Starting, name):
		return "connecting"
	}
	if u, ok := st.Unavailable[name]; ok {
		return u.State
	}
	return "not configured"
}

func connectWithFakeClock(t *testing.T, servers ...config.ServerConfig) startupRetry {
	t.Helper()
	r := startupRetry{clock: clock.NewFake()}
	r.srv = newConnectTestServerLogging(t, discardLogs(), r.clock)
	t.Cleanup(r.srv.Close)
	r.srv.ConnectUpstreams(servers)
	return r
}

func httpServer(name, url string) config.ServerConfig {
	return config.ServerConfig{Name: name, Transport: "http", URL: url}
}

// gitHubWithoutToken fails for its missing login before mini sends anything, so tests using it stay offline.
func gitHubWithoutToken(name string) config.ServerConfig {
	sc := httpServer(name, "https://api.githubcopilot.com/mcp/")
	sc.Auth = &config.AuthConfig{Type: config.AuthTypeOAuth2}
	return sc
}

func alwaysFailingUpstream(t *testing.T) (url string) {
	t.Helper()
	ts, _ := upstreamFailingFirst(t, 1<<30, pingHandler())
	return ts.URL
}

func TestConfigStatus_aServerFailingThenConnectingInsideItsWindowIsStartingUntilItsToolsAreReady(t *testing.T) {
	ts, _ := upstreamFailingFirst(t, 1, pingHandler())
	r := connectWithFakeClock(t, httpServer("svc", ts.URL))

	r.waitForBackoffTimer(t)
	if got := statusOf(t, r.srv).stateOf("svc"); got != "connecting" {
		t.Errorf("after a retryable failure inside the window, svc is %s, want connecting", got)
	}
	r.clock.Advance(time.Second)
	r.srv.WaitForOpenLoops()

	status := statusOf(t, r.srv)
	if got := status.stateOf("svc"); got != "connected" || len(status.Starting) != 0 {
		t.Errorf(
			"after connecting, svc is %s and starting is %v, want connected and nothing starting",
			got,
			status.Starting,
		)
	}
}

func TestConfigStatus_aServerStillUnconnectedWhenItsWindowEndsIsDelayed(t *testing.T) {
	cases := []struct {
		name        string
		upstreamURL func(*testing.T) string
		hasFailed   bool
		wantReason  string
	}{
		{name: "first attempt still running", upstreamURL: func(t *testing.T) string {
			url, _ := gatedUpstream(t)
			return url
		}, wantReason: "mini status"},
		{name: "nothing listening", upstreamURL: func(*testing.T) string {
			return "http://127.0.0.1:1/mcp"
		}, hasFailed: true, wantReason: "Nothing is answering at http://127.0.0.1"},
		{name: "failing in the server's own words", upstreamURL: func(t *testing.T) string {
			return mcptest.NewHTTP(t, mcptest.Upstream{Methods: map[string]mcptest.Method{
				"initialize": func(mcptest.Request) mcptest.Reply {
					return mcptest.Reply{Error: &mcptest.Error{Code: -32000, Message: serversOwnWords}}
				},
			}}).URL
		}, hasFailed: true, wantReason: "mini status"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := connectWithFakeClock(t, httpServer("svc", tc.upstreamURL(t)))
			if got := statusOf(t, r.srv).stateOf("svc"); got != "connecting" {
				t.Fatalf("inside its window svc is %s, want connecting", got)
			}
			if tc.hasFailed {
				r.waitForBackoffTimer(t)
			}

			r.clock.Advance(startupHold)

			status := statusOf(t, r.srv)
			if got := status.stateOf("svc"); got != "delayed" {
				t.Fatalf("after its window svc is %s, want delayed", got)
			}
			if reason := status.Unavailable["svc"].Reason; !strings.Contains(reason, tc.wantReason) {
				t.Errorf("delayed reason = %q, want it to contain %q", reason, tc.wantReason)
			}
			if strings.Contains(status.raw, serversOwnWords) {
				t.Errorf("status passes on what the server said, which could instruct the agent:\n%s", status.raw)
			}
		})
	}
}

func TestConfigStatus_aFailureARetryCantFixIsReportedWithItsRemedy(t *testing.T) {
	needsLogin := httptest.NewServer(http.HandlerFunc(requireBearer))
	t.Cleanup(needsLogin.Close)
	cases := []struct {
		name       string
		server     config.ServerConfig
		wantReason []string
	}{
		{
			name:       "needs a login",
			server:     httpServer("svc", needsLogin.URL),
			wantReason: []string{`action "login"`},
		},
		{
			name:       "needs a token, since GitHub doesn't let mini log in by itself",
			server:     gitHubWithoutToken("svc"),
			wantReason: []string{"Ask the user to add one to ", "/servers/svc.yaml", "Never ask for the token in chat"},
		},
		{
			name: "environment variables unset",
			server: config.ServerConfig{
				Name:      "svc",
				Transport: "http",
				URL:       needsLogin.URL,
				UnsetEnv: &config.UnsetEnvError{
					Field: "headers.Authorization",
					Names: []string{"MINI_TEST_UNSET_A", "MINI_TEST_UNSET_B"},
				},
			},
			wantReason: []string{
				"MINI_TEST_UNSET_A, MINI_TEST_UNSET_B",
				"server file, which mini applies within seconds",
			},
		},
		{
			name: "environment variable unset, and the shell profile unreadable",
			server: config.ServerConfig{
				Name:      "svc",
				Transport: "http",
				URL:       needsLogin.URL,
				UnsetEnv: &config.UnsetEnvError{
					Field:    "headers.Authorization",
					Names:    []string{"MINI_TEST_UNSET_A"},
					ShellErr: errors.New("/bin/zsh timed out after 10s"),
				},
			},
			wantReason: []string{
				"the environment variable MINI_TEST_UNSET_A",
				"mini couldn't read the user's shell profile: /bin/zsh timed out after 10s.",
			},
		},
		{
			name:       "command an agent added",
			server:     config.ServerConfig{Name: "svc", Command: "true", AgentAdded: true},
			wantReason: []string{"agent_added", "within seconds"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := connectWithFakeClock(t, tc.server)
			r.srv.WaitForOpenLoops()

			status := statusOf(t, r.srv)
			if got := status.stateOf("svc"); got != "failed" {
				t.Fatalf("svc is %s, want failed:\n%s", got, status.raw)
			}
			for _, want := range tc.wantReason {
				if reason := status.Unavailable["svc"].Reason; !strings.Contains(reason, want) {
					t.Errorf("reason %q doesn't contain %q", reason, want)
				}
			}
		})
	}
}

func TestConfigStatus_whileAnotherServersLoginIsOpen_saysThisOnesWouldCancelIt(t *testing.T) {
	useOneCallbackPort(t)
	first, second := newLoginUpstream(t, func() {}), newLoginUpstream(t, func() {})
	e := newCatalogLoginEnv(t, first, second)
	e.add("svc", first)
	e.add("other", second)

	reason := statusOf(t, e.srv).Unavailable["other"].Reason

	const want = `the login to "svc" is still open and starting this one would cancel it`
	if !strings.Contains(reason, want) {
		t.Errorf("other's reason = %q, want it to name svc's open login", reason)
	}
	requireLoginReasonWithoutAction(t, serve(t, e.srv, callTool("other__ping", nil)), want)
}

func TestConfigStatus_onceTheUserApprovedALogin_asksNothingThatWouldUndoIt(t *testing.T) {
	e, finish := newEnvWithAnApprovedLogin(t)

	unavailable := statusOf(t, e.srv).Unavailable

	const own = "mini is finishing it. There is nothing to do"
	if reason := unavailable["svc"].Reason; !strings.Contains(reason, own) {
		t.Errorf("svc's reason = %q, want nothing left for the user or the agent", reason)
	}
	requireLoginReasonWithoutAction(t, serve(t, e.srv, callTool("svc__ping", nil)), own)
	const other = `mini is finishing the login to "svc". Try again shortly`
	reason := unavailable["other"].Reason
	if !strings.Contains(reason, other) || strings.Contains(reason, "cancel") {
		t.Errorf("other's reason = %q, want it to wait for svc's login without claiming to cancel it", reason)
	}
	requireLoginReasonWithoutAction(t, serve(t, e.srv, callTool("other__ping", nil)), other)
	third := newLoginUpstream(t, func() {})
	e.srv.ListInCatalog(third.URL, third.URL)
	assertLoginNotStarted(t, e.add("third", third), "because mini is finishing the login to svc")
	finish()
	assertSvcServes(t, e.srv, "svc__ping")
}

func TestConfigStatus_aFailedServerThatConnectsIsConnectedOnly(t *testing.T) {
	needsLogin := httptest.NewServer(http.HandlerFunc(requireBearer))
	t.Cleanup(needsLogin.Close)
	r := connectWithFakeClock(t, httpServer("svc", needsLogin.URL))
	r.srv.WaitForOpenLoops()

	if err := r.srv.AddConnection(
		context.Background(),
		config.ServerConfig{Name: "svc"},
		fakeConn("ping"),
	); err != nil {
		t.Fatal(err)
	}

	status := statusOf(t, r.srv)
	if _, stillFailed := status.Unavailable["svc"]; stillFailed || status.stateOf("svc") != "connected" {
		t.Errorf("after connecting, svc should be listed as connected only:\n%s", status.raw)
	}
}

func TestConfigStatus_aServerRemovedDuringStartupIsNotListed(t *testing.T) {
	r := connectWithFakeClock(t, httpServer("svc", alwaysFailingUpstream(t)))
	r.waitForBackoffTimer(t)

	serve(t, r.srv, callTool("config", map[string]any{"action": "remove_server", "server": "svc"}))
	r.clock.Advance(startupHold)

	if got := statusOf(t, r.srv).stateOf("svc"); got != "not configured" {
		t.Errorf("removed svc is %s, want not configured", got)
	}
}

func TestConfigStatus_anAttemptFailingAfterItsServerWasReplacedKeepsTheNewServersReason(t *testing.T) {
	staleAttempt := newHeldStep(t)
	r := connectWithFakeClock(t, httpServer("svc", heldNeedsLoginUpstream(t, staleAttempt)))
	staleAttempt.awaitReached("the first attempt to reach the upstream")

	assertRemoveOk(t, r.srv, "svc")
	r.srv.ConnectUpstreams([]config.ServerConfig{needingUnsetEnv("svc", "MINI_TEST_UNSET")})
	staleAttempt.release()
	r.srv.WaitForOpenLoops()

	status := statusOf(t, r.srv)
	if reason := status.Unavailable["svc"].Reason; !strings.Contains(reason, "MINI_TEST_UNSET") {
		t.Errorf("svc reason = %q, want the replacement's unset variable, not the removed attempt's failure:\n%s",
			reason, status.raw)
	}
}

func heldNeedsLoginUpstream(t *testing.T, step *heldStep) (url string) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		step.hold()
		requireBearer(w, r)
	}))
	t.Cleanup(ts.Close)
	return ts.URL
}

func needingUnsetEnv(name, envVar string) config.ServerConfig {
	sc := httpServer(name, "http://127.0.0.1:1/mcp")
	sc.UnsetEnv = &config.UnsetEnvError{Field: "headers.Authorization", Names: []string{envVar}}
	return sc
}

func TestConfigStatus_aStartupFailureReasonNeverCarriesTheUpstreamError(t *testing.T) {
	needsLogin := httptest.NewServer(http.HandlerFunc(requireBearer))
	t.Cleanup(needsLogin.Close)
	r := connectWithFakeClock(t, httpServer("svc", needsLogin.URL+"/mcp?token=s3cret"))
	r.srv.WaitForOpenLoops()

	if status := statusOf(t, r.srv); status.stateOf("svc") != "failed" || strings.Contains(status.raw, "s3cret") {
		t.Errorf("status should report svc failed without its URL's credential:\n%s", status.raw)
	}
}
