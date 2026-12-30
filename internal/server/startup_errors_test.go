//go:build test

package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/mcptest"
)

type missingToolError struct {
	Error     string          `json:"error"`
	Message   string          `json:"message"`
	Retryable bool            `json:"retryable"`
	Action    json.RawMessage `json:"action"`
}

func missingToolErrorOf(t *testing.T, resp map[string]any) missingToolError {
	t.Helper()
	result, _ := resp["result"].(map[string]any)
	if result == nil || result["isError"] != true {
		t.Fatalf("want a tool error result the model reads, got %v", resp)
	}
	var got missingToolError
	if err := json.Unmarshal([]byte(toolResultText(t, resp)), &got); err != nil {
		t.Fatalf("tool error isn't a JSON envelope: %v\n%s", err, toolResultText(t, resp))
	}
	return got
}

func requireLoginReasonWithoutAction(t *testing.T, resp map[string]any, reason string) {
	t.Helper()
	got := missingToolErrorOf(t, resp)
	if got.Error != "server_needs_login" || !strings.Contains(got.Message, reason) || got.Action != nil {
		t.Errorf("got error %q, message %q, action %q. Want server_needs_login, message containing %q, and no action",
			got.Error,
			got.Message,
			got.Action,
			reason,
		)
	}
}

func TestMissingTool_aConfiguredServerThatIsNotConnectedSaysWhy(t *testing.T) {
	needsLogin := httptest.NewServer(http.HandlerFunc(requireBearer))
	t.Cleanup(needsLogin.Close)
	cases := []struct {
		name          string
		start         func(t *testing.T) startupRetry
		want          string
		wantRetryable bool
		wantAction    string
	}{
		{name: "connecting", want: "server_starting", wantRetryable: true, start: func(t *testing.T) startupRetry {
			url, _ := gatedUpstream(t)
			return connectWithFakeClock(t, httpServer("svc", url))
		}},
		{name: "delayed", want: "server_delayed", wantRetryable: true, start: func(t *testing.T) startupRetry {
			url, _ := gatedUpstream(t)
			r := connectWithFakeClock(t, httpServer("svc", url))
			r.clock.Advance(startupHold)
			return r
		}},
		{
			name:       "needs a login",
			want:       "server_needs_login",
			wantAction: `"login"`,
			start: func(t *testing.T) startupRetry {
				return settledStartup(t, httpServer("svc", needsLogin.URL))
			},
		},
		{name: "needs a token", want: "server_needs_token", start: func(t *testing.T) startupRetry {
			return settledStartup(t, gitHubWithoutToken("svc"))
		}},
		{name: "environment variables unset", want: "server_needs_env", start: func(t *testing.T) startupRetry {
			return settledStartup(t, config.ServerConfig{
				Name: "svc", Transport: "http", URL: needsLogin.URL,
				UnsetEnv: &config.UnsetEnvError{Field: "headers.Authorization", Names: []string{"MINI_TEST_UNSET"}},
			})
		}},
		{name: "command an agent added", want: "server_not_trusted", start: func(t *testing.T) startupRetry {
			return settledStartup(t, config.ServerConfig{Name: "svc", Command: "true", AgentAdded: true})
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := tc.start(t)

			got := missingToolErrorOf(
				t,
				serve(t, r.srv, callTool("svc__ping", nil)),
			)

			if got.Error != tc.want || got.Retryable != tc.wantRetryable || string(got.Action) != tc.wantAction {
				t.Errorf("error = %+v, want error %q, retryable %v, action %q",
					got, tc.want, tc.wantRetryable, tc.wantAction)
			}
			if !strings.Contains(got.Message, `"svc"`) {
				t.Errorf("message %q doesn't name the server", got.Message)
			}
		})
	}
}

func settledStartup(t *testing.T, sc config.ServerConfig) startupRetry {
	t.Helper()
	r := connectWithFakeClock(t, sc)
	r.srv.WaitForOpenLoops()
	return r
}

func TestMissingTool_isInvalidParamsWhenTheServerCanNotExplainIt(t *testing.T) {
	cases := []struct {
		name   string
		server string
	}{
		{name: "server isn't configured", server: "nowhere"},
		{name: "connected server has no such tool", server: "ready"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := settledStartup(
				t,
				httpServer("ready", mcptest.NewHTTP(t, mcptest.Upstream{Tools: pingTools}).URL),
			).srv

			resp := serve(t, srv, callTool(tc.server+"__missing", map[string]any{}))
			if code := rpcErrorCode(resp); code != -32602 {
				t.Errorf("call = %v, want JSON-RPC invalid params", resp)
			}
		})
	}
}

func rpcErrorCode(resp map[string]any) float64 {
	errVal, _ := resp["error"].(map[string]any)
	code, _ := errVal["code"].(float64)
	return code
}
