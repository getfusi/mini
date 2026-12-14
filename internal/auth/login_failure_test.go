//go:build test

package auth_test

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/auth"
	"github.com/getfusi/mini/internal/auth/authtest"
	"github.com/getfusi/mini/internal/webtheme"
)

func TestPKCECallback_FailedExchange_PageSaysWhatHappenedAndWhatToDo(t *testing.T) {
	for _, tc := range []struct {
		name, body, message, command, hidden string
		status                               int
	}{
		{
			name:    "expiredCode",
			status:  http.StatusBadRequest,
			body:    `{"error":"invalid_grant","error_description":"code expired"}`,
			message: "The sign-in took too long, or this link was already used.",
			command: "mini login example",
			hidden:  "invalid_grant",
		},
		{
			name:    "rejectedConfiguredClient",
			status:  http.StatusUnauthorized,
			body:    `{"error":"invalid_client"}`,
			message: "The provider rejected the client configured for this server.",
			command: "mini login example",
		},
		{
			name:    "providerDown",
			status:  http.StatusBadGateway,
			body:    strings.Repeat("<p>bad gateway</p>", 50_000),
			message: "The provider is unavailable right now.",
			command: "mini login example",
			hidden:  "bad gateway",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mock := authtest.NewTokenServer(t)
			mock.RespondWith(tc.status, tc.body)
			login := authtest.StartLogin(t, mock.AuthConfig())

			response := requestLoginCallback(t, login, url.Values{"code": {"synthetic-code"}})

			requireFailurePage(t, response.body, failurePage{message: tc.message, command: tc.command})
			if tc.hidden != "" && strings.Contains(response.body, tc.hidden) {
				t.Errorf("page shows raw detail %q: %q", tc.hidden, response.body)
			}
			if err := waitForLogin(t, login); err == nil {
				t.Fatal("Wait succeeded, want the failed exchange")
			}
		})
	}
}

func TestPKCECallback_UnreachableTokenEndpoint_PageSaysProviderIsUnavailable(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedAddr := listener.Addr().String()
	listener.Close() //nolint:errcheck
	cfg := authtest.NewTokenServer(t).AuthConfig()
	cfg.TokenURL = "http://" + closedAddr + "/token"
	login := authtest.StartLogin(t, cfg)

	response := requestLoginCallback(t, login, url.Values{"code": {"synthetic-code"}})

	requireFailurePage(
		t,
		response.body,
		failurePage{message: "The provider is unavailable right now.", command: "mini login example"},
	)
	if strings.Contains(response.body, closedAddr) || strings.Contains(response.body, "dial") {
		t.Errorf("page shows the network error: %q", response.body)
	}
}

func TestPKCECallback_ProviderError_PageSaysWhatToDo(t *testing.T) {
	for _, tc := range []struct {
		name, code, message, command string
	}{
		{name: "declined", code: "access_denied", message: "Access was denied", command: "mini login example"},
		{name: "providerDown", code: "temporarily_unavailable", message: "The provider is unavailable right now.", command: "mini login example"},
		{name: "rejectedClient", code: "unauthorized_client", message: "rejected the client configured", command: "mini login example"},
		{name: "other", code: "invalid_scope", message: "mini couldn&#39;t finish signing in.", command: "mini login example"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			login := authtest.StartLogin(t, authtest.NewTokenServer(t).AuthConfig())

			response := requestLoginCallback(t, login, url.Values{"error": {tc.code}})

			requireFailurePage(t, response.body, failurePage{message: tc.message, command: tc.command})
		})
	}
}

func TestExplainLogin_saysWhatThePageSays(t *testing.T) {
	for _, tc := range []struct {
		name string
		code string
		want string
	}{
		{name: "declined", code: "access_denied", want: "Access was denied, so example isn't connected to mini.\nTo sign in again, run:\n  mini login example"},
		{
			name: "providerDown", code: "temporarily_unavailable",
			want: "The provider is unavailable right now.\nTry again later. To sign in again, run:\n  mini login example",
		},
		{
			name: "otherShowsTheDetail", code: "invalid_scope",
			want: "mini couldn't finish signing in.\nTo sign in again, run:\n  mini login example\n  detail: oauth authorization failed: invalid_scope",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			login := authtest.StartLogin(t, authtest.NewTokenServer(t).AuthConfig())
			requestLoginCallback(t, login, url.Values{"error": {tc.code}})

			_, err := login.Wait(t.Context())

			if got := auth.ExplainLogin("example", err); got != tc.want {
				t.Errorf("ExplainLogin = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestExplainLogin_otherErrorsReadAsThemselves(t *testing.T) {
	if got := auth.ExplainLogin("example", errors.New("login failed")); got != "login failed" {
		t.Errorf("ExplainLogin = %q, want the error's own text", got)
	}
}

func TestExplainLogin_timeoutSaysSoAndNamesTheRetryCommand(t *testing.T) {
	err := fmt.Errorf("auth flow: %w", context.DeadlineExceeded)
	want := "Sign-in timed out: the browser didn't come back to mini within 15 minutes.\n" +
		"To sign in again, run:\n  mini login example"
	if got := auth.ExplainLogin("example", err); got != want {
		t.Errorf("ExplainLogin = %q, want %q", got, want)
	}
}

type failurePage struct {
	message, command string
}

func TestPKCECallback_RejectedClient_AdviceFitsWhereTheClientCameFrom(t *testing.T) {
	for _, tc := range []struct {
		name    string
		client  auth.LoginClient
		message string
		command string
		then    string
	}{
		{
			name:    "registered",
			client:  auth.LoginClient{ID: "registered-client"},
			message: "The provider no longer accepts the client mini registered for this server.",
			command: "mini rm example",
			then:    "mini add example --url https://mcp.example.test/mcp",
		},
		{
			name:    "metadataDocument",
			client:  auth.LoginClient{ID: auth.ClientMetadataURL},
			message: "The provider doesn&#39;t accept mini&#39;s published client.",
			command: "mini login example",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mock := authtest.NewTokenServer(t)
			mock.RespondWith(http.StatusUnauthorized, `{"error":"invalid_client"}`)
			login := authtest.StartLoginWithClient(t, mock.AuthConfig(), tc.client)

			response := requestLoginCallback(t, login, url.Values{"code": {"synthetic-code"}})

			requireFailurePage(t, response.body, failurePage{message: tc.message, command: tc.command})
			if tc.then != "" && !strings.Contains(response.body, "<code>"+tc.then+"</code>") {
				t.Errorf("page is missing the command that adds the server back, %q: %q", tc.then, response.body)
			}
		})
	}
}

func requireFailurePage(t *testing.T, body string, want failurePage) {
	t.Helper()
	message, command := want.message, want.command
	if !strings.Contains(body, message) {
		t.Errorf("page is missing message %q: %q", message, body)
	}
	if !strings.Contains(body, "<code>"+command+"</code>") {
		t.Errorf("page is missing next step %q: %q", command, body)
	}
	if size := len(body) - len(webtheme.InlineCSS()) - markDataLen(t); size > 16_000 {
		t.Errorf("page is %d bytes besides the theme and mark, want the detail trimmed", size)
	}
}

func markDataLen(t *testing.T) int {
	t.Helper()
	mark, err := webtheme.Files.ReadFile("mini-mark.webp")
	if err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodedLen(len(mark))
}
