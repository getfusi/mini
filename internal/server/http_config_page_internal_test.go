//go:build test

package server

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
	"github.com/getfusi/mini/internal/daemon"
)

const configPageTestToken = "daemon-token"

func newConfigPageServer(t *testing.T) *Server {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.ResponseDir = t.TempDir()
	srv := New(Params{
		Config: cfg, ConfigDir: t.TempDir(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		DaemonAuthToken: configPageTestToken, ServeConfigPage: true,
	})
	t.Cleanup(srv.Close)
	return srv
}

type configPagePost struct {
	srv            *Server
	bearer, server string
}

func postConfigPage(t *testing.T, p configPagePost) (int, daemon.ConfigPageResponse) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1"+daemon.ConfigPagePath,
		strings.NewReader(`{"server":"`+p.server+`"}`))
	req.Header.Set("Authorization", "Bearer "+p.bearer)
	rec := httptest.NewRecorder()
	p.srv.ServeHTTP(rec, req)
	var reply daemon.ConfigPageResponse
	json.Unmarshal(rec.Body.Bytes(), &reply) //nolint:errcheck // a refused request's body is plain text
	return rec.Code, reply
}

func TestServeConfigPage_refusesARequestWithoutTheDaemonsToken(t *testing.T) {
	srv := newConfigPageServer(t)
	configtest.WriteServer(t, srv.configDir, config.ServerConfig{Name: "svc", URL: "https://mcp.example.com/mcp"})
	for _, bearer := range []string{"", "not-the-token"} {
		status, reply := postConfigPage(t, configPagePost{srv: srv, bearer: bearer, server: "svc"})
		if status != http.StatusUnauthorized || reply.URL != "" {
			t.Errorf("bearer %q: %d %+v, want 401 and no link", bearer, status, reply)
		}
	}
}

func TestServeConfigPage_aNameWithNoFileGetsAMessageNamingMiniLs(t *testing.T) {
	srv := newConfigPageServer(t)

	status, reply := postConfigPage(t, configPagePost{srv: srv, bearer: configPageTestToken, server: "missing"})

	if status != http.StatusNotFound || reply.Error != "unknown_server" || !strings.Contains(reply.Message, "mini ls") {
		t.Errorf("POST for an unknown name = %d %+v, want 404 unknown_server naming mini ls", status, reply)
	}
}

func TestServeConfigPage_aServerWithAFileGetsALinkToItsPage(t *testing.T) {
	srv := newConfigPageServer(t)
	configtest.WriteServer(t, srv.configDir, config.ServerConfig{Name: "svc", URL: "https://mcp.example.com/mcp"})

	status, reply := postConfigPage(t, configPagePost{srv: srv, bearer: configPageTestToken, server: "svc"})

	if status != http.StatusOK || !strings.HasPrefix(reply.URL, "http://127.0.0.1:") {
		t.Errorf("POST = %d %+v, want 200 and a link to the page", status, reply)
	}
}
