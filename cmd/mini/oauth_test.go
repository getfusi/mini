//go:build test

package main

import (
	"io"
	"log/slog"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/getfusi/mini/internal/auth"
	"github.com/getfusi/mini/internal/auth/authtest"
	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
)

func TestBuildAndStartConnecting_validAndDisabledOAuthServers_makeNoTokenRequests(t *testing.T) {
	configDir := t.TempDir()
	tokenEp := newTestTokenEndpoint(t)
	mcp := newTestMCPUpstream(t)
	servers := []config.ServerConfig{
		oauthServerConfig(
			oauthServerConfigParams{Name: "live", MCPURL: mcp.srv.URL, TokenURL: tokenEp.TokenURL(), Enabled: true},
		),
		oauthServerConfig(
			oauthServerConfigParams{
				Name:     "idle",
				MCPURL:   "http://localhost:1",
				TokenURL: tokenEp.TokenURL(),
				Enabled:  false,
			},
		),
	}
	validTok := &oauth2.Token{AccessToken: "stored-access", RefreshToken: "r1", Expiry: time.Now().Add(time.Hour)}
	authtest.SaveToken(
		t,
		authtest.TokenFile{ConfigDir: configDir, ServerName: "live", Server: servers[0], Token: validTok},
	)
	expiredTok := &oauth2.Token{AccessToken: "dead-access", RefreshToken: "r2", Expiry: time.Now().Add(-time.Hour)}
	authtest.SaveToken(
		t,
		authtest.TokenFile{ConfigDir: configDir, ServerName: "idle", Server: servers[1], Token: expiredTok},
	)
	srv := startFromConfigDir(t,
		BuildServerParams{
			Cfg: &config.Config{}, ConfigDir: configDir,
			Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Servers: servers,
		},
	)
	defer srv.Close()
	awaitConnected(t, srv, "live")
	if got := mcp.srv.Last("tools/list").Header.Get("Authorization"); got != "Bearer stored-access" {
		t.Errorf("upstream Authorization = %v, want stored token via provider", got)
	}
	if tokenEp.Hits.Load() != 0 {
		t.Errorf("token endpoint hits at startup = %d, want 0", tokenEp.Hits.Load())
	}
}

func TestBuildAndStartConnecting_oauthServerWithHandSetHeaderAndNoToken_usesHandSetHeader(t *testing.T) {
	mcp := newTestMCPUpstream(t)
	sc := oauthServerConfig(
		oauthServerConfigParams{Name: "pat", MCPURL: mcp.srv.URL, TokenURL: "http://localhost:1/token", Enabled: true},
	)
	sc.Headers = map[string]string{"Authorization": "Bearer pat-123"}
	srv := startFromConfigDir(t,
		BuildServerParams{
			Cfg: &config.Config{}, ConfigDir: t.TempDir(),
			Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Servers: []config.ServerConfig{sc},
		},
	)
	defer srv.Close()
	awaitConnected(t, srv, "pat")
	if got := mcp.srv.Last("tools/list").Header.Get("Authorization"); got != "Bearer pat-123" {
		t.Errorf("upstream Authorization = %v, want the hand-set header", got)
	}
}

func TestServe_tokenExpiresMidSession_toolCallRefreshesAndSucceeds(t *testing.T) {
	t.Run("rejected_with_401", func(t *testing.T) {
		tok := &oauth2.Token{AccessToken: "stored-access", RefreshToken: "r1", Expiry: time.Now().Add(time.Hour)}
		s := newOAuthTestSetup(t, tok, nil)
		s.upstream.revokedAccessToken.Store("stored-access")
		resp := serveSingleProxyCall(t, s.srv, "live__t1")
		assertToolCallOK(t, resp)
		if got := s.token.Hits.Load(); got != 1 {
			t.Errorf("token endpoint hits = %d, want 1", got)
		}
		s.token.Mu.Lock()
		got := s.token.LastRefresh
		s.token.Mu.Unlock()
		if got != "r1" {
			t.Errorf("refresh_token sent = %q, want r1", got)
		}
		if got := s.upstream.srv.Last("tools/call").Header.Get("Authorization"); got != "Bearer refreshed" {
			t.Errorf("tools/call Authorization = %q, want Bearer refreshed", got)
		}
		login, err := auth.LoadLogin(s.configDir, "live")
		if err != nil {
			t.Fatalf("LoadLogin: %v", err)
		}
		saved := login.Token
		if saved.AccessToken != "refreshed" {
			t.Errorf("persisted access = %q, want refreshed", saved.AccessToken)
		}
		if saved.RefreshToken != "rotated" {
			t.Errorf("persisted refresh = %q, want rotated", saved.RefreshToken)
		}
	})

	t.Run("expired_by_clock", func(t *testing.T) {
		clk := clock.NewFake()
		tok := &oauth2.Token{AccessToken: "stored-access", RefreshToken: "r1", Expiry: clk.Now().Add(time.Hour)}
		s := newOAuthTestSetup(t, tok, clk)
		if s.token.Hits.Load() != 0 {
			t.Fatal("token endpoint was hit during connect with a still-valid token")
		}
		clk.Advance(2 * time.Hour)
		resp := serveSingleProxyCall(t, s.srv, "live__t1")
		assertToolCallOK(t, resp)
		if got := s.token.Hits.Load(); got != 1 {
			t.Errorf("token endpoint hits = %d, want 1 (proactive refresh on expired token)", got)
		}
		if got := s.upstream.srv.Last("tools/call").Header.Get("Authorization"); got != "Bearer refreshed" {
			t.Errorf("tools/call Authorization = %q, want Bearer refreshed", got)
		}
	})
}

type toolListingCommand struct {
	name string
	run  func(configDir string) error
}

func toolListingCommands() []toolListingCommand {
	return []toolListingCommand{
		{
			"ls SERVER",
			func(dir string) error { return runList(listParams{ConfigDir: dir, Out: io.Discard}, []string{"live"}) },
		},
		{"status without a daemon", func(dir string) error { return runStatus(dir, io.Discard) }},
		{"test", func(dir string) error { return runTest(dir, 5*time.Second, io.Discard) }},
	}
}

func TestToolListingCommands_sendTheServersOwnHeaderOverASavedLogin(t *testing.T) {
	for _, cmd := range toolListingCommands() {
		t.Run(cmd.name, func(t *testing.T) {
			expired := &oauth2.Token{
				AccessToken:  "stored-access",
				RefreshToken: "r1",
				Expiry:       time.Now().Add(-time.Hour),
			}
			s := writeOAuthServerWithLogin(t, expired)
			s.server.Headers = map[string]string{"Authorization": "Bearer pat-123"}
			configtest.WriteServer(t, s.configDir, s.server)

			if err := cmd.run(s.configDir); err != nil {
				t.Fatalf("%s: %v", cmd.name, err)
			}

			if got := s.upstream.srv.Last("tools/list").Header.Get("Authorization"); got != "Bearer pat-123" {
				t.Errorf("tools/list Authorization = %q, want the hand-set Bearer pat-123", got)
			}
			if hits := s.token.Hits.Load(); hits != 0 {
				t.Errorf("token endpoint hits = %d, want 0: the saved login isn't used", hits)
			}
		})
	}
}

func TestToolListingCommands_renewALoginTheServerTurnsAway(t *testing.T) {
	for _, cmd := range toolListingCommands() {
		t.Run(cmd.name, func(t *testing.T) {
			valid := &oauth2.Token{AccessToken: "stored-access", RefreshToken: "r1", Expiry: time.Now().Add(time.Hour)}
			s := writeOAuthServerWithLogin(t, valid)
			s.upstream.revokedAccessToken.Store("stored-access")

			if err := cmd.run(s.configDir); err != nil {
				t.Fatalf("%s: %v", cmd.name, err)
			}

			if hits := s.token.Hits.Load(); hits != 1 {
				t.Errorf("token endpoint hits = %d, want 1", hits)
			}
			if got := s.upstream.srv.Last("tools/list").Header.Get("Authorization"); got != "Bearer refreshed" {
				t.Errorf("tools/list Authorization = %q, want Bearer refreshed", got)
			}
			if login, err := auth.LoadLogin(s.configDir, "live"); err != nil || login.Token.AccessToken != "refreshed" {
				t.Errorf("saved login = %+v, %v; want the refreshed access token", login, err)
			}
		})
	}
}
