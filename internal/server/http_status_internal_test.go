//go:build test

package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/configui"
	"github.com/getfusi/mini/internal/daemon"
)

func getStatus(t *testing.T, srv *Server, bearer string) (int, configui.StatusReport) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1"+daemon.StatusPath, nil)
	req.Header.Set("Authorization", "Bearer "+bearer)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	var report configui.StatusReport
	json.Unmarshal(rec.Body.Bytes(), &report) //nolint:errcheck // a refused request's body is plain text
	return rec.Code, report
}

func TestServeStatus_refusesARequestWithoutTheDaemonsToken(t *testing.T) {
	srv := newConfigPageServer(t)

	if status, _ := getStatus(t, srv, "not-the-token"); status != http.StatusUnauthorized {
		t.Errorf("GET %s with a wrong token = %d, want 401", daemon.StatusPath, status)
	}
}

func TestServeStatus_reportsWhatTheRunningMiniSees(t *testing.T) {
	srv := newConfigPageServer(t)
	srv.settingsErr = errors.New("parse config /x/config.yaml: yaml: line 1: oops")
	srv.recordConfigServers([]config.ServerConfig{{Name: "linear", URL: "https://mcp.linear.app/mcp"}})
	srv.recordFailure(srv.upstreams.get("linear"), needsEnvStatus{envVars: []string{"LINEAR_KEY"}})

	status, report := getStatus(t, srv, configPageTestToken)

	if status != http.StatusOK || !strings.Contains(report.SettingsError, "line 1") {
		t.Fatalf("GET %s = %d %+v, want 200 with the settings error", daemon.StatusPath, status, report)
	}
	i := slices.IndexFunc(report.Servers, func(v configui.ServerView) bool { return v.Name == "linear" })
	if i < 0 || report.Servers[i].State != configui.StateFailed ||
		!slices.Equal(report.Servers[i].MissingEnv, []string{"LINEAR_KEY"}) {
		t.Errorf("servers = %+v, want linear failed for LINEAR_KEY", report.Servers)
	}
}
