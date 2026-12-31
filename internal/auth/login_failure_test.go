//go:build test

package auth_test

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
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
			message: "The login took too long, or this link was already used.",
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
		{name: "other", code: "invalid_scope", message: "mini couldn&#39;t finish logging in.", command: "mini login example"},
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
		{name: "declined", code: "access_denied", want: "Access was denied, so example isn't connected to mini.\nTo log in again, run:\n  mini login example"},
		{
			name: "providerDown", code: "temporarily_unavailable",
			want: "The provider is unavailable right now.\nTry again later. To log in again, run:\n  mini login example",
		},
		{
			name: "otherShowsTheDetail", code: "invalid_scope",
			want: "mini couldn't finish logging in.\nTo log in again, run:\n  mini login example\n  detail: oauth authorization failed: invalid_scope",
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
	want := "Login timed out: the browser didn't come back to mini within 15 minutes.\n" +
		"To log in again, run:\n  mini login example"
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
		url     string
		message string
		command string
		then    string
	}{
		{
			name:    "registered",
			client:  auth.LoginClient{ID: "registered-client"},
			url:     "https://mcp.example.test/mcp;version=2&mode=full",
			message: "The provider no longer accepts the client mini registered for this server.",
			command: "mini rm example",
			then:    "mini add example --url 'https://mcp.example.test/mcp;version=2&mode=full'",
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
			cfg := mock.AuthConfig()
			cfg.ResourceURL = tc.url
			login := authtest.StartLoginWithClient(t, cfg, tc.client)

			response := requestLoginCallback(t, login, url.Values{"code": {"synthetic-code"}})

			requireFailurePage(t, response.body, failurePage{message: tc.message, command: tc.command})
			if tc.then != "" {
				requireReaddCommand(t, response.body, auth.ExplainLogin("example", waitForLogin(t, login)), tc.then)
			}
		})
	}
}

func requireReaddCommand(t *testing.T, page, explanation, want string) {
	t.Helper()
	_, after, _ := strings.Cut(page, "<code>mini add ")
	commandTail, _, _ := strings.Cut(after, "</code>")
	if got := "mini add " + html.UnescapeString(commandTail); got != want {
		t.Errorf("browser command = %q, want %q", got, want)
	}
	if !strings.Contains("\n"+explanation+"\n", "\n  "+want+"\n") {
		t.Errorf("terminal explanation = %q, want command line %q", explanation, want)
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

func TestPKCECallback_pageShowsOutcomeOffline(t *testing.T) {
	for _, tc := range []struct {
		name        string
		query       url.Values
		status      int
		outcome     string
		namesServer bool
	}{
		{name: "signedIn", query: url.Values{"code": {"synthetic-code"}}, status: http.StatusOK, outcome: "example is now connected to mini.", namesServer: true},
		{name: "declined", query: url.Values{"error": {"access_denied"}}, status: http.StatusOK, outcome: "Access was denied, so example isn't connected to mini.", namesServer: true},
		{name: "declinedShowsReason", query: url.Values{"error": {"access_denied"}, "error_description": {"User is not assigned to the client application"}}, status: http.StatusOK, outcome: "User is not assigned to the client application", namesServer: true},
		{name: "providerError", query: url.Values{"error": {"server_error"}}, status: http.StatusOK, outcome: "Login failed", namesServer: true},
		{name: "missingCode", query: url.Values{}, status: http.StatusBadRequest, outcome: "Login failed", namesServer: true},
		{name: "stateMismatchHidesServer", query: url.Values{"state": {"wrong-state"}}, status: http.StatusBadRequest, outcome: "Old login link"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			login := authtest.StartLogin(t, authtest.NewTokenServer(t).AuthConfig())
			response := requestLoginCallback(t, login, tc.query)
			if response.status != tc.status || !strings.Contains(html.UnescapeString(response.body), tc.outcome) {
				t.Fatalf(
					"callback = %d, want %d with %q; body %q",
					response.status,
					tc.status,
					tc.outcome,
					response.body,
				)
			}
			requireLoginPageNamesServer(t, response.body, tc.namesServer)
			requireOfflineLoginPage(t, response)
		})
	}
}

func TestPKCECallback_repeatedOrStaleCallback_isNotShownAsAFailure(t *testing.T) {
	login := authtest.StartLogin(t, authtest.NewTokenServer(t).AuthConfig())
	requestLoginCallback(t, login, url.Values{"code": {"synthetic-code"}})
	for _, tc := range []struct {
		name, label, title string
		query              url.Values
		status             int
	}{
		{name: "repeated", label: "Already received", title: "example login received", query: url.Values{"code": {"synthetic-code"}}, status: http.StatusConflict},
		{name: "stale", label: "Old login link", title: "old login link", query: url.Values{"state": {"wrong-state"}}, status: http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := requestLoginCallback(t, login, tc.query)
			body := html.UnescapeString(response.body)
			if response.status != tc.status || !strings.Contains(body, tc.label) ||
				!strings.Contains(body, "<title>"+tc.title+" · mini</title>") {
				t.Fatalf(
					"callback = %d, want %d labeled %q titled %q; body %q",
					response.status,
					tc.status,
					tc.label,
					tc.title,
					body,
				)
			}
			if strings.Contains(body, "Login failed") ||
				strings.Contains(body, `class="sign-in-status sign-in-danger`) {
				t.Errorf("%s callback is shown as a failed sign-in; body %q", tc.name, body)
			}
		})
	}
}

func requireLoginPageNamesServer(t *testing.T, body string, want bool) {
	t.Helper()
	for _, identity := range []string{">example</h1>", ">mcp.example.test</p>"} {
		if strings.Contains(body, identity) != want {
			t.Errorf("callback page contains %q = %v, want %v; body %q", identity, !want, want, body)
		}
	}
}

func requireOfflineLoginPage(t *testing.T, response loginCallbackResponse) {
	t.Helper()
	if got := response.header.Get("Content-Type"); got != "text/html; charset=utf-8" {
		t.Errorf("Content-Type = %q, want text/html; charset=utf-8", got)
	}
	csp := response.header.Get("Content-Security-Policy")
	if !strings.HasPrefix(csp, "default-src 'none';") {
		t.Errorf("Content-Security-Policy = %q, want default-src 'none' so the page loads nothing", csp)
	}
	if !strings.Contains(response.body, `rel="icon" type="image/png" href="data:image/png;base64,`) ||
		!strings.Contains(csp, "img-src data:") {
		t.Errorf(
			"callback page lacks the embedded mini favicon the CSP allows; CSP %q, body %.300q",
			csp,
			response.body,
		)
	}
	// The callback server closes once the login finishes, so the theme's font must ship in the page.
	if !strings.Contains(csp, "font-src data:") || !strings.Contains(response.body, `url("data:font/woff2;base64,`) {
		t.Errorf("callback page doesn't embed the theme font the CSP allows; CSP %q", csp)
	}
}
