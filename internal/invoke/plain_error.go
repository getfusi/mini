package invoke

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"syscall"

	"github.com/getfusi/mini/internal/transport"
)

// PlainError says a failure in one sentence a user can act on: a connection failure with the server's
// URL, for mini status, the config page and mini add, or what is wrong with a login, for the CLI's
// commands. Unwrap keeps the whole chain, so errors.Is and the debug log still see what went wrong
// underneath.
type PlainError struct {
	Msg string
	Err error
}

func (e *PlainError) Error() string { return e.Msg }
func (e *PlainError) Unwrap() error { return e.Err }

// PlainConnectError rewrites the common ways a server URL fails, naming the URL without its query or
// userinfo; any other error keeps its text, with that part of a URL in it cut the same way.
func PlainConnectError(url string, err error) error {
	// A handshake timeout already names the setting to raise, which says more than "didn't answer".
	if err == nil || url == "" || errors.Is(err, transport.ErrReauthRequired) ||
		errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if msg := plainReason(transport.DisplayURL(url), err); msg != "" {
		return &PlainError{Msg: msg, Err: err}
	}
	return transport.RedactedError(err)
}

func plainReason(url string, err error) string {
	if reason := networkReason(url, err); reason != "" {
		return reason
	}
	if reason := tlsReason(url, err); reason != "" {
		return reason
	}
	return httpReason(url, err)
}

func networkReason(url string, err error) string {
	var dnsErr *net.DNSError
	var netErr net.Error
	switch {
	case strings.Contains(err.Error(), "unsupported protocol scheme"):
		return fmt.Sprintf("%s isn't a web address. A server's URL starts with https:// or http://.", url)
	case errors.Is(err, syscall.ECONNREFUSED):
		return fmt.Sprintf("Nothing is answering at %s. Check the URL, or start the server.", url)
	case errors.As(err, &dnsErr) && dnsErr.IsNotFound:
		return fmt.Sprintf("%s doesn't exist: no address was found for %s. Check the URL.", url, dnsErr.Name)
	case errors.As(err, &netErr) && netErr.Timeout():
		return fmt.Sprintf("%s didn't answer in time. Check the URL and your network.", url)
	}
	return ""
}

func tlsReason(url string, err error) string {
	var unknownAuthority x509.UnknownAuthorityError
	var hostname x509.HostnameError
	var invalid x509.CertificateInvalidError
	var notTLS tls.RecordHeaderError
	switch {
	case errors.As(err, &unknownAuthority), errors.As(err, &hostname), errors.As(err, &invalid):
		return fmt.Sprintf("%s's certificate isn't trusted, so mini didn't connect.", url)
	case errors.As(err, &notTLS):
		return fmt.Sprintf(
			"%s doesn't answer over HTTPS. If the server only speaks HTTP, start its URL with http://.",
			url,
		)
	}
	return ""
}

func httpReason(url string, err error) string {
	var unauthorized *transport.UnauthorizedError
	if errors.As(err, &unauthorized) {
		return fmt.Sprintf("%s turned mini away (401). Check the token in the server's file.", url)
	}
	var status *transport.HTTPStatusError
	if !errors.As(err, &status) {
		return ""
	}
	switch code := status.StatusCode; {
	case code == http.StatusForbidden:
		return fmt.Sprintf("%s refused access (403). Check that the token has the permissions this server needs.", url)
	case code == http.StatusNotFound:
		return fmt.Sprintf("%s says there's nothing there (404). Check the server's URL.", url)
	case code >= 500:
		return fmt.Sprintf("%s had a problem on its side (%d). Try again later.", url, code)
	}
	return ""
}
