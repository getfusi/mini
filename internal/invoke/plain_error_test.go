//go:build test

package invoke_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"
	"syscall"
	"testing"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/invoke"
	"github.com/getfusi/mini/internal/transport"
)

const serverURL = "https://mcp.example.test/mcp"

type timeoutErr struct{}

func (timeoutErr) Error() string   { return "i/o timeout" }
func (timeoutErr) Timeout() bool   { return true }
func (timeoutErr) Temporary() bool { return true }

func TestPlainConnectError_commonFailures_readAsOneSentenceWithTheURL(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{
			"not a web address", &url.Error{Op: "Post", URL: "ftp://x", Err: errors.New(`unsupported protocol scheme "ftp"`)},
			serverURL + " isn't a web address. A server's URL starts with https:// or http://.",
		},
		{
			"refused", &net.OpError{Op: "dial", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)},
			"Nothing is answering at " + serverURL + ". Check the URL, or start the server.",
		},
		{
			"no such host", &net.DNSError{Name: "mcp.example.test", IsNotFound: true},
			serverURL + " doesn't exist: no address was found for mcp.example.test. Check the URL.",
		},
		{
			"timeout", &net.OpError{Op: "dial", Err: timeoutErr{}},
			serverURL + " didn't answer in time. Check the URL and your network.",
		},
		{
			"untrusted certificate", &url.Error{Op: "Post", Err: x509.UnknownAuthorityError{}},
			serverURL + "'s certificate isn't trusted, so mini didn't connect.",
		},
		{
			"not HTTPS",
			tls.RecordHeaderError{Msg: "first record does not look like a TLS handshake"},
			serverURL + " doesn't answer over HTTPS. If the server only speaks HTTP, start its URL with http://.",
		},
		{
			"401", &transport.UnauthorizedError{WWWAuthenticate: "Bearer"},
			serverURL + " turned mini away (401). Check the token in the server's file.",
		},
		{
			"403", &transport.HTTPStatusError{Method: "initialize", StatusCode: 403},
			serverURL + " refused access (403). Check that the token has the permissions this server needs.",
		},
		{
			"404", &transport.HTTPStatusError{Method: "initialize", StatusCode: 404},
			serverURL + " says there's nothing there (404). Check the server's URL.",
		},
		{
			"5xx", &transport.HTTPStatusError{Method: "initialize", StatusCode: 502},
			serverURL + " had a problem on its side (502). Try again later.",
		},
		{
			"5xx on a later page of the tool list",
			fmt.Errorf("%w: page 2: %w", transport.ErrToolListCutShort, &transport.HTTPStatusError{StatusCode: 502}),
			"Couldn't get the full tool list. " + serverURL + " had a problem on its side (502). Try again later.",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			chain := fmt.Errorf("list tools from example: http server/discover: %w", tc.err)
			got := invoke.PlainConnectError(serverURL, chain)
			if got.Error() != tc.want {
				t.Errorf("got  %q\nwant %q", got.Error(), tc.want)
			}
			if !errors.Is(got, tc.err) {
				t.Errorf("the plain error must keep the chain for errors.Is and the debug log")
			}
		})
	}
}

func TestPlainConnectError_otherErrors_areReturnedAsTheyAre(t *testing.T) {
	reauth := fmt.Errorf(
		"example needs a login; run `mini login example`: %w",
		transport.ErrReauthRequired,
	)
	odd := errors.New("something mini has no sentence for")
	for name, tc := range map[string]struct {
		url string
		err error
	}{
		"a login is needed":    {serverURL, reauth},
		"an unmapped error":    {serverURL, odd},
		"a command, not a URL": {"", &net.DNSError{Name: "x", IsNotFound: true}},
		"a handshake timeout":  {serverURL, fmt.Errorf("no reply within handshake_timeout (30s): %w", context.DeadlineExceeded)},
	} {
		if got := invoke.PlainConnectError(tc.url, tc.err); !errors.Is(got, tc.err) || got.Error() != tc.err.Error() {
			t.Errorf("%s: got %q, want the error unchanged", name, got)
		}
	}
}

func TestOpen_aURLNothingListensOn_saysSoInOneSentence(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close() //nolint:errcheck // Closed so nothing answers at addr.
	target := "http://" + addr + "/mcp"
	_, _, err = invoke.Open(context.Background(), invoke.OpenParams{DialParams: invoke.DialParams{
		Config: &config.Config{}, Server: config.ServerConfig{Name: "example", Transport: "http", URL: target},
		ConfigDir: t.TempDir(),
	}})
	if err == nil || !strings.HasPrefix(err.Error(), "Nothing is answering at "+target) {
		t.Fatalf("Open error = %v, want it to start with %q", err, "Nothing is answering at "+target)
	}
}

func TestPlainConnectError_aURLWithCredentials_namesItWithoutThem(t *testing.T) {
	const secretURL = "http://demo:hunter2@127.0.0.1:1/mcp?api_key=SECRETKEY"
	refused := &url.Error{
		Op:  "Post",
		URL: "http://demo:***@127.0.0.1:1/mcp?api_key=SECRETKEY",
		Err: syscall.ECONNREFUSED,
	}
	unmapped := &url.Error{Op: "Post", URL: refused.URL, Err: errors.New("stream error")}

	for name, err := range map[string]error{"mapped": refused, "unmapped": unmapped} {
		got := invoke.PlainConnectError(secretURL, err).Error()
		if strings.Contains(got, "hunter2") || strings.Contains(got, "SECRETKEY") || strings.Contains(got, "demo:") ||
			!strings.Contains(got, "http://127.0.0.1:1/mcp") {
			t.Errorf("%s: message = %q, want the URL's scheme, host and path only", name, got)
		}
	}
}
