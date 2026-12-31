//go:build test

package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/transport"
)

// net/http masks the password as *** but keeps the query, so both forms are covered.
func credentialedCallError() error {
	return fmt.Errorf("call search: %w", &url.Error{
		Op:  "Post",
		URL: "http://demo:***@127.0.0.1:1/mcp?api_key=SECRETKEY",
		Err: errors.New("connection refused"),
	})
}

func assertNoCredentials(t *testing.T, where, got string) {
	t.Helper()
	if strings.Contains(got, "SECRETKEY") || strings.Contains(got, "demo:") ||
		!strings.Contains(got, "http://127.0.0.1:1/mcp") {
		t.Errorf("%s = %q, want the URL's scheme, host and path with no query or userinfo", where, got)
	}
}

func TestProxyToolFailure_aURLWithCredentials_reachesTheAgentWithoutThem(t *testing.T) {
	result, err := proxyToolFailure(proxyCallParams{}, nil, credentialedCallError())
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}

	assertNoCredentials(t, "tool error", string(body))
}

func TestCLICallError_aURLWithCredentials_reachesTheTerminalWithoutThem(t *testing.T) {
	srv := newInternalTestServer(t)

	failure := srv.cliCallError(upstreamNamed("svc"), credentialedCallError())

	assertNoCredentials(t, "mini call error", failure.Message)
}

func TestUpstreamStats_aCallErrorWithCredentials_recordsLastErrorWithoutThem(t *testing.T) {
	u := &upstreamServer{cfg: config.ServerConfig{Name: "svc"}}

	u.recordCallError(credentialedCallError())

	lastError, _ := u.stats()["last_error"].(string)
	assertNoCredentials(t, "last_error", lastError)
}

func TestProxyToolFailure_aServerNeedingALogin_sendsTheAgentToTheLoginThatFitsIt(t *testing.T) {
	const loginAction, miniLogin = `call config with action "login" and server "svc"`, "run `mini login svc`"
	for name, tc := range map[string]struct {
		agentAdded bool
		want       string
	}{"agent-added": {true, loginAction}, "user-added": {false, miniLogin}} {
		t.Run(name, func(t *testing.T) {
			u := &upstreamServer{cfg: config.ServerConfig{Name: "svc", AgentAdded: tc.agentAdded}}
			err := fmt.Errorf("connect: %w", transport.NotLoggedInError("svc"))

			result, failure := proxyToolFailure(proxyCallParams{Upstream: u}, nil, err)
			u.recordCallError(err)

			if failure != nil {
				t.Fatal(failure)
			}
			for where, got := range map[string]string{
				"tool error": fmt.Sprintf("%+v", result), "status last_error": fmt.Sprint(u.stats()["last_error"]),
			} {
				if !strings.Contains(got, tc.want) {
					t.Errorf("%s = %q, want it to say %q", where, got, tc.want)
				}
			}
		})
	}
}
