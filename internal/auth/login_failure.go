package auth

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"syscall"
	"time"

	"github.com/getfusi/mini/internal/shellquote"
	"github.com/getfusi/mini/internal/termtext"
	"github.com/getfusi/mini/internal/transport"

	"golang.org/x/oauth2"
)

type loginFailure int

const (
	loginFailed loginFailure = iota
	loginCodeExpired
	loginClientRejected
	loginProviderUnavailable
)

func classifyLoginFailure(err error) loginFailure {
	code, status := loginErrorCode(err)
	switch {
	case code == "invalid_grant":
		return loginCodeExpired
	case code == "invalid_client" || code == "unauthorized_client":
		return loginClientRejected
	case code == "server_error" || code == "temporarily_unavailable" || status >= http.StatusInternalServerError:
		return loginProviderUnavailable
	case isNetworkFailure(err):
		return loginProviderUnavailable
	default:
		return loginFailed
	}
}

func loginErrorCode(err error) (code string, status int) {
	var providerErr *providerError
	if errors.As(err, &providerErr) {
		return providerErr.code, 0
	}
	var retrieveErr *oauth2.RetrieveError
	if errors.As(err, &retrieveErr) {
		if retrieveErr.Response != nil {
			status = retrieveErr.Response.StatusCode
		}
		return retrieveErr.ErrorCode, status
	}
	return "", 0
}

// isNetworkFailure is narrow on purpose: a TLS failure, a blocked redirect or a refused private
// address is a lasting problem whose detail the user needs, not an outage to wait out.
func isNetworkFailure(err error) bool {
	var dnsErr *net.DNSError
	var netErr net.Error
	return errors.As(err, &dnsErr) ||
		errors.As(err, &netErr) && netErr.Timeout() ||
		errors.Is(err, context.DeadlineExceeded) ||
		errors.Is(err, syscall.ECONNREFUSED) ||
		errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, syscall.ENETUNREACH) ||
		errors.Is(err, syscall.EHOSTUNREACH)
}

type clientSource int

const (
	clientRegistered clientSource = iota
	clientConfigured
	clientMetadataDocument
)

func clientSourceOf(client LoginClient) clientSource {
	switch {
	case client.Configured:
		return clientConfigured
	case client.ID == ClientMetadataURL:
		return clientMetadataDocument
	default:
		return clientRegistered
	}
}

func failedLoginResultPage(target loginTarget, client clientSource, err error) loginPage {
	page := loginPage{Target: target, Next: retryLogin(target)}
	switch classifyLoginFailure(err) {
	case loginCodeExpired:
		page.Message = "The login took too long, or this link was already used."
	case loginClientRejected:
		page.Message, page.Next = rejectedClientAdvice(target, client)
		page.Detail = loginPageDetail(err)
	case loginProviderUnavailable:
		// The raw error can be a gateway's HTML page or a local network detail, neither of which helps here.
		page.Message = "The provider is unavailable right now."
		page.Next.Hint = "Try again later. " + page.Next.Hint
	case loginFailed:
		page.Message = "mini couldn't finish logging in."
		page.Detail = loginPageDetail(err)
	}
	return page
}

// staleSignInPage names no server: the request didn't prove it belongs to this login.
func staleSignInPage() loginPage {
	return loginPage{
		Status:  statusOldLink,
		Message: "This page is from an earlier or different login.",
		Next:    nextStep{Hint: "If you're still logging in, use the newest login tab. Otherwise close this one."},
	}
}

func missingCodePage(target loginTarget) loginPage {
	return loginPage{
		Target:  target,
		Message: "The provider sent back no login code.",
		Next:    retryLogin(target),
	}
}

func alreadyReceivedPage(target loginTarget) loginPage {
	return loginPage{
		Target:  target,
		Status:  statusAlreadyReceived,
		Message: "mini already received this login.",
		Next:    nextStep{Hint: "Your terminal shows whether it worked. You can close this tab."},
	}
}

func loginPageDetail(err error) string {
	return printableLoginText(transport.RedactedError(err).Error(), loginPageDetailBytes)
}

type nextStep struct {
	Hint     string
	Commands []string
}

func (n nextStep) text() string {
	lines := append([]string{n.Hint}, n.Commands...)
	return strings.Join(lines, "\n  ")
}

type failedLogin struct {
	page loginPage
	err  error
}

func (f *failedLogin) Error() string { return f.err.Error() }

func (f *failedLogin) Unwrap() error { return f.err }

// LoginTimeout is how long a sign-in waits for the browser to come back, long enough for a
// provider's consent screen with a password manager or a second factor in between.
const LoginTimeout = 15 * time.Minute

func ExplainLogin(server string, err error) string {
	// Past LoginTimeout the callback port is closed, so only the terminal can explain.
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Sprintf("Login timed out: the browser didn't come back to mini within %d minutes.\n",
			int(LoginTimeout/time.Minute)) + retryLogin(newLoginTarget(server, "")).text()
	}
	var failed *failedLogin
	if !errors.As(err, &failed) {
		// Escaped because the text can hold an authorization server's reply.
		return termtext.Safe(transport.RedactedError(err).Error())
	}
	lines := []string{failed.page.Message, failed.page.Next.text()}
	if failed.page.Detail != "" {
		lines = append(lines, "  detail: "+failed.page.Detail)
	}
	return strings.Join(lines, "\n")
}

func retryLogin(target loginTarget) nextStep {
	if target.Name == "" {
		return nextStep{Hint: "Close this tab and log in again."}
	}
	return nextStep{Hint: "To log in again, run:", Commands: []string{"mini login " + target.Name}}
}

// rejectedClientAdvice fits the fix to where the client came from: only a client mini registered
// itself is replaced by adding the server again, and removing a server deletes a configured client.
func rejectedClientAdvice(target loginTarget, client clientSource) (string, nextStep) {
	retry := retryLogin(target)
	switch client {
	case clientConfigured:
		retry.Hint = "Check auth.client_id and auth.client_secret in this server's settings. " + retry.Hint
		return "The provider rejected the client configured for this server.", retry
	case clientMetadataDocument:
		retry.Hint = "Set auth.client_id to a client registered with the provider. " + retry.Hint
		return "The provider doesn't accept mini's published client.", retry
	case clientRegistered:
		if target.Name == "" {
			return rejectedRegistration, nextStep{
				Hint: "Remove the server with mini rm, then add it again with mini add.",
			}
		}
		return rejectedRegistration, readdServer(target)
	}
	return rejectedRegistration, retry
}

func readdServer(target loginTarget) nextStep {
	if target.URL == "" {
		return nextStep{
			Hint:     "Remove the server, then add it again with mini add:",
			Commands: []string{"mini rm " + target.Name},
		}
	}
	return nextStep{
		Hint: "Remove the server, then add it again:",
		Commands: []string{
			"mini rm " + target.Name,
			"mini add " + target.Name + " --url " + shellquote.Word(target.URL),
		},
	}
}

const rejectedRegistration = "The provider no longer accepts the client mini registered for this server."
