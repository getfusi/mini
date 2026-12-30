//go:build test

package ops_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/getfusi/mini/internal/auth"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/ops"
	"github.com/getfusi/mini/internal/testutil"
	"github.com/getfusi/mini/internal/transport"
)

func unauthorized(challenge string) error {
	return &transport.UnauthorizedError{WWWAuthenticate: challenge}
}

func prmServer(t *testing.T, withPRM bool) string {
	t.Helper()
	auth.UseLoopbackHTTPClient()
	auth.UseLoopbackEndpoints()
	t.Cleanup(auth.ResetEndpointValidation)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !withPRM || r.URL.Path != "/.well-known/oauth-protected-resource" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		metadata := map[string]any{
			"resource":              "http://" + r.Host,
			"authorization_servers": []string{"https://as.example.com"},
		}
		json.NewEncoder(w).Encode(metadata) //nolint:errcheck
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func httpServer(url string) config.ServerConfig {
	return config.ServerConfig{Name: "svc", Transport: "http", URL: url}
}

func TestIsCatalogLogin(t *testing.T) {
	for _, tc := range []struct {
		name, url string
		want      bool
	}{
		{"the catalog's address", "https://mcp.notion.com/mcp", true},
		{"the host in capitals", "https://MCP.Notion.com/mcp", true},
		{"a slash after a bare host", "https://mcp.stripe.com/", true},
		{"a missing slash after a bare host", "https://mcp.miro.com", true},
		{"http", "http://mcp.notion.com/mcp", false},
		{"another port", "https://mcp.notion.com:8443/mcp", false},
		{"another path on the host", "https://mcp.notion.com/sse", false},
		{"a slash after the path", "https://mcp.notion.com/mcp/", false},
		{"a path that resolves to the catalog's", "https://mcp.notion.com/x/../mcp", false},
		{"a query", "https://mcp.notion.com/mcp?next=evil", false},
		{"an empty query", "https://mcp.notion.com/mcp?", false},
		{"a fragment", "https://mcp.notion.com/mcp#x", false},
		{"a user", "https://user@mcp.notion.com/mcp", false},
		{"the catalog's host as a user", "https://mcp.notion.com@evil.example/mcp", false},
		{"the catalog's host as a subdomain", "https://mcp.notion.com.evil.example/mcp", false},
		{"a misspelled host", "https://mcp.noti0n.com/mcp", false},
		{"a dot after the host", "https://mcp.notion.com./mcp", false},
		{"a Cyrillic letter in the host", "https://mcp.n\u043etion.com/mcp", false},
		{"a backslash before another host", `https://mcp.notion.com\@evil.example/mcp`, false},
		{"a catalog server that needs a token", "https://api.githubcopilot.com/mcp/", false},
		{"a catalog server without a login", "https://mcp.deepwiki.com/mcp", false},
		{"no URL", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ops.IsCatalogLogin(tc.url); got != tc.want {
				t.Errorf("IsCatalogLogin(%q) = %v, want %v", tc.url, got, tc.want)
			}
		})
	}
}

func TestDetectOAuth(t *testing.T) {
	ctx := context.Background()

	t.Run("bearer challenge records the marker", func(t *testing.T) {
		dir := tempDir(t)
		got, err := ops.DetectOAuth(
			ctx,
			ops.DetectOAuthParams{
				ConfigDir: dir,
				Server:    httpServer("https://example.com/mcp"),
				ConnErr:   unauthorized("Bearer"),
			},
		)
		if err != nil || !got {
			t.Fatalf("got (%v, %v), want (true, nil)", got, err)
		}
		if !config.IsOAuthDetected(dir, "svc") {
			t.Error("marker not written")
		}
	})

	t.Run("no challenge but a PRM document records the marker", func(t *testing.T) {
		dir := tempDir(t)
		got, err := ops.DetectOAuth(
			ctx,
			ops.DetectOAuthParams{ConfigDir: dir, Server: httpServer(prmServer(t, true)), ConnErr: unauthorized("")},
		)
		if err != nil || !got {
			t.Fatalf("got (%v, %v), want (true, nil)", got, err)
		}
		if !config.IsOAuthDetected(dir, "svc") {
			t.Error("marker not written")
		}
	})

	t.Run("no challenge and no PRM document is not OAuth", func(t *testing.T) {
		dir := tempDir(t)
		got, err := ops.DetectOAuth(
			ctx,
			ops.DetectOAuthParams{ConfigDir: dir, Server: httpServer(prmServer(t, false)), ConnErr: unauthorized("")},
		)
		if err != nil || got {
			t.Fatalf("got (%v, %v), want (false, nil)", got, err)
		}
		if config.IsOAuthDetected(dir, "svc") {
			t.Error("marker written without confirmation")
		}
	})

	t.Run("non-Bearer challenge is not OAuth", func(t *testing.T) {
		dir := tempDir(t)
		got, err := ops.DetectOAuth(
			ctx,
			ops.DetectOAuthParams{
				ConfigDir: dir,
				Server:    httpServer("https://example.com/mcp"),
				ConnErr:   unauthorized(`Basic realm="x"`),
			},
		)
		if err != nil || got || config.IsOAuthDetected(dir, "svc") {
			t.Errorf(
				"got (%v, %v), marker=%v, want (false, nil) and no marker",
				got,
				err,
				config.IsOAuthDetected(dir, "svc"),
			)
		}
	})

	t.Run("a connection error that is not a 401 is not OAuth", func(t *testing.T) {
		dir := tempDir(t)
		got, err := ops.DetectOAuth(
			ctx,
			ops.DetectOAuthParams{
				ConfigDir: dir,
				Server:    httpServer("https://example.com/mcp"),
				ConnErr:   errors.New("connection refused"),
			},
		)
		if err != nil || got || config.IsOAuthDetected(dir, "svc") {
			t.Errorf(
				"got (%v, %v), marker=%v, want (false, nil) and no marker",
				got,
				err,
				config.IsOAuthDetected(dir, "svc"),
			)
		}
	})

	t.Run("already recorded short-circuits without probing or rewriting", func(t *testing.T) {
		dir := tempDir(t)
		if err := config.MarkOAuthDetected(dir, "svc"); err != nil {
			t.Fatal(err)
		}
		got, err := ops.DetectOAuth(
			ctx,
			ops.DetectOAuthParams{
				ConfigDir: dir,
				Server:    httpServer("https://example.com/mcp"),
				ConnErr:   errors.New("connection refused"),
			},
		)
		if err != nil || !got {
			t.Errorf("got (%v, %v), want (true, nil) from the recorded marker", got, err)
		}
	})

	t.Run("marker write failure is returned", func(t *testing.T) {
		notADir := filepath.Join(tempDir(t), "file")
		testutil.WriteFile(t, notADir, "")
		got, err := ops.DetectOAuth(
			ctx,
			ops.DetectOAuthParams{
				ConfigDir: notADir,
				Server:    httpServer("https://example.com/mcp"),
				ConnErr:   unauthorized("Bearer"),
			},
		)
		if err == nil || got {
			t.Errorf("got (%v, %v), want (false, error)", got, err)
		}
	})
}

func TestDetectOAuth_ineligibleServers(t *testing.T) {
	cases := []struct {
		name string
		edit func(*config.ServerConfig)
	}{
		{
			"auth already configured",
			func(sc *config.ServerConfig) { sc.Auth = &config.AuthConfig{Type: config.AuthTypeOAuth2} },
		},
		{"stdio transport", func(sc *config.ServerConfig) { sc.Transport = "stdio" }},
		{
			"static auth header",
			func(sc *config.ServerConfig) { sc.Headers = map[string]string{"Authorization": "Bearer tok"} },
		},
		{
			"custom-named credential header",
			func(sc *config.ServerConfig) { sc.Headers = map[string]string{"X-Api-Key": "key"} },
		},
		{"added by an agent", func(sc *config.ServerConfig) { sc.AgentAdded = true }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := tempDir(t)
			sc := httpServer("https://example.com/mcp")
			tc.edit(&sc)
			got, err := ops.DetectOAuth(
				context.Background(),
				ops.DetectOAuthParams{ConfigDir: dir, Server: sc, ConnErr: unauthorized("Bearer")},
			)
			if err != nil || got || config.IsOAuthDetected(dir, "svc") {
				t.Errorf(
					"got (%v, %v), marker=%v, want (false, nil) and no marker",
					got,
					err,
					config.IsOAuthDetected(dir, "svc"),
				)
			}
		})
	}
}
