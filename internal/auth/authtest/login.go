//go:build test

package authtest

import (
	"cmp"
	"net"
	"testing"

	"github.com/getfusi/mini/internal/auth"
	"github.com/getfusi/mini/internal/config"
)

// StartLogin starts a BrowserLogin with ac's configured client on a free IPv4 loopback port and
// closes it at test cleanup.
func StartLogin(t *testing.T, ac *config.AuthConfig) *auth.BrowserLogin {
	t.Helper()
	return StartLoginWithClient(t, ac, auth.LoginClient{ID: ac.ClientID, Configured: true})
}

func StartLoginWithClient(t *testing.T, ac *config.AuthConfig, client auth.LoginClient) *auth.BrowserLogin {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	login, err := auth.StartBrowserLogin(
		ac,
		listener,
		auth.ResolvedLogin{
			Client:     client,
			Issuer:     auth.ExpectedIssuer{Issuer: ac.Issuer},
			ServerName: "example",
			ServerURL:  cmp.Or(ac.ResourceURL, "https://mcp.example.test/mcp"),
		},
	)
	if err != nil {
		t.Fatalf("StartBrowserLogin: %v", err)
	}
	t.Cleanup(func() { login.Close() }) //nolint:errcheck
	return login
}

func RequireCallbackPortReleased(t *testing.T, login *auth.BrowserLogin) {
	t.Helper()
	listener, err := net.Listen("tcp", LoopbackRedirectURI(t, login.AuthURL()).Host)
	if err != nil {
		t.Fatalf("callback port still bound: %v", err)
	}
	listener.Close()
}
