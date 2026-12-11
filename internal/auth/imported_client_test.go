//go:build test

package auth_test

import (
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/agents"
	"github.com/getfusi/mini/internal/auth"
	"github.com/getfusi/mini/internal/auth/authtest"
)

func TestBeginLogin_ClaudeImportedOAuthApp_AuthorizesWithItsClientIDAndPort(t *testing.T) {
	mock := authtest.NewTokenServer(t)
	auth.UseConfiguredCallbackPort()
	t.Cleanup(auth.UseEphemeralCallbackPort)
	_, portText, err := net.SplitHostPort(freeLoopbackAddr(t))
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(portText) //nolint:errcheck // SplitHostPort returned a numeric port
	entry := fmt.Sprintf(
		`{"mcpServers":{"acme":{"type":"http","url":"%s/mcp","oauth":{"clientId":"imported-client","callbackPort":%d}}}}`,
		mock.Srv.URL,
		port,
	)
	servers, err := agents.ParseClaude([]byte(entry))
	if err != nil {
		t.Fatalf("ParseClaude: %v", err)
	}
	sc := servers["acme"].Config
	sc.Auth.Issuer = mock.Srv.URL // the one setting an import can't know; the user adds it, as docs/logins.md says

	login, err := auth.BeginLogin(t.Context(), sc, beginLoginParams(t))
	if err != nil {
		t.Fatalf("BeginLogin: %v", err)
	}
	defer login.Close() //nolint:errcheck

	authURL, err := url.Parse(login.AuthURL())
	if err != nil {
		t.Fatal(err)
	}
	redirect, err := url.Parse(authURL.Query().Get("redirect_uri"))
	if err != nil {
		t.Fatal(err)
	}
	if got := authURL.Query().Get("client_id"); got != "imported-client" {
		t.Errorf("client_id = %q, want the imported one", got)
	}
	if redirect.Port() != portText {
		t.Errorf("redirect_uri = %q, want port %s from the import", redirect, portText)
	}
}

func TestBeginLogin_ClaudeImportedOAuthApp_WithoutIssuerNamesTheSetting(t *testing.T) {
	mock := authtest.NewTokenServer(t)
	entry := fmt.Sprintf(
		`{"mcpServers":{"acme":{"type":"http","url":"%s/mcp","oauth":{"clientId":"imported-client"}}}}`, mock.Srv.URL)
	servers, err := agents.ParseClaude([]byte(entry))
	if err != nil {
		t.Fatalf("ParseClaude: %v", err)
	}

	_, err = auth.BeginLogin(t.Context(), servers["acme"].Config, beginLoginParams(t))

	if err == nil || !strings.Contains(err.Error(), "auth.issuer") {
		t.Errorf("BeginLogin error = %v, want it to name auth.issuer", err)
	}
}
