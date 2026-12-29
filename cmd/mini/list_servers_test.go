package main

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/getfusi/mini/internal/auth/provider"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
	"github.com/getfusi/mini/internal/mcptest"
	"github.com/getfusi/mini/internal/testutil"
)

func TestRunListShowsConnectionStates(t *testing.T) {
	dir := t.TempDir()
	ready := mcptest.NewHTTP(t, mcptest.Upstream{})
	unauthorized := testutil.Serve(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("WWW-Authenticate", "Bearer")
		w.WriteHeader(http.StatusUnauthorized)
	})
	var disabledRequests atomic.Int64
	disabled := testutil.Serve(t, func(w http.ResponseWriter, _ *http.Request) {
		disabledRequests.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	})
	for _, sc := range []config.ServerConfig{
		{Name: "ready", Transport: "http", URL: ready.URL},
		{Name: "login", Transport: "http", URL: unauthorized.URL},
		{Name: "token", Transport: "http", URL: unauthorized.URL, Headers: map[string]string{"Authorization": "Bearer x"}},
		{
			Name: "github", Transport: "http", URL: "https://api.githubcopilot.com/mcp/",
			Auth: &config.AuthConfig{Type: config.AuthTypeOAuth2},
		},
		{Name: "disabled", Transport: "http", URL: disabled.URL, Enabled: new(false)},
		{Name: "failed", Transport: "http", URL: disabled.URL},
	} {
		configtest.WriteServer(t, dir, sc)
	}
	testutil.WriteFile(t, filepath.Join(dir, "servers", "broken.yaml"), "transport: [broken")
	var out bytes.Buffer
	if err := runList(listParams{ConfigDir: dir, Out: &out}, nil); err != nil {
		t.Fatalf("runList: %v", err)
	}
	got := strings.Join(strings.Fields(out.String()), " ")
	for _, want := range []string{"ready http ready", "login http needs-login", "token http token-refused", "github http needs-token", "disabled http disabled", "failed http failed", "broken - invalid"} {
		if !strings.Contains(got, want) {
			t.Errorf("list missing %q: %s", want, out.String())
		}
	}
	if calls := disabledRequests.Load(); calls != 1 {
		t.Errorf("failed and disabled servers made %d requests, want only one from failed", calls)
	}
}

func TestProbeServerListDoesNotSerializeConnections(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	rows := probeServerList(
		ctx,
		probeWith(config.DefaultConfig(), t.TempDir(), provider.NewRegistry()),
		config.Servers{Loaded: slowServerWaitingOnHealthyServer(t)},
	)
	if rows[0].State != "failed" || rows[1].State != "ready" {
		t.Fatalf("states = %q, %q; want failed, ready", rows[0].State, rows[1].State)
	}
}

func TestPrintStatusTableDoesNotSerializeConnections(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var out bytes.Buffer
	failed, err := printStatusTable(statusTableParams{
		Context: ctx,
		Probe:   probeWith(config.DefaultConfig(), t.TempDir(), provider.NewRegistry()),
		Out:     &out,
		Servers: config.Servers{Loaded: slowServerWaitingOnHealthyServer(t)},
	})
	if err != nil {
		t.Fatalf("printStatusTable: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if !failed || len(lines) != 3 || !strings.HasPrefix(lines[1], "slow ") ||
		!strings.HasPrefix(strings.Join(strings.Fields(lines[2]), " "), "healthy http ok ") {
		t.Fatalf("failed = %v, status table:\n%s\nwant slow failed then healthy ok", failed, out.String())
	}
}

func slowServerWaitingOnHealthyServer(t *testing.T) []config.ServerConfig {
	t.Helper()
	ready := mcptest.NewHTTP(t, mcptest.Upstream{})
	readyStarted := make(chan struct{})
	var start sync.Once
	healthy := testutil.Serve(t, func(w http.ResponseWriter, r *http.Request) {
		start.Do(func() { close(readyStarted) })
		ready.Config.Handler.ServeHTTP(w, r)
	})
	releaseSlow := make(chan struct{})
	slow := testutil.Serve(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-readyStarted:
		case <-releaseSlow:
		case <-r.Context().Done():
		}
		w.WriteHeader(http.StatusInternalServerError)
	})
	t.Cleanup(func() { close(releaseSlow) })
	return []config.ServerConfig{
		{Name: "slow", Transport: "http", URL: slow.URL},
		{Name: "healthy", Transport: "http", URL: healthy.URL},
	}
}

func TestRunListShowsServerWithBrokenProjectionsAsReady(t *testing.T) {
	dir := t.TempDir()
	upstream := mcptest.NewHTTP(t, mcptest.Upstream{})
	configtest.WriteServer(t, dir, config.ServerConfig{Name: "badproj", Transport: "http", URL: upstream.URL})
	configtest.WriteRawProjections(
		configtest.WriteRawProjectionsParams{T: t, Dir: dir, ServerName: "badproj", Projections: `"*": [bad]`},
	)
	var out bytes.Buffer
	if err := runList(listParams{ConfigDir: dir, Out: &out}, nil); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(strings.Fields(out.String()), " "); !strings.Contains(got, "badproj http ready") {
		t.Errorf("server that still connects is not ready: %s", out.String())
	}
}

func TestCheckServersDoesNotSerializeConnections(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	started := make(chan struct{})
	probe := func(ctx context.Context, sc config.ServerConfig) (int, error) {
		if sc.Name == "two" {
			close(started)
			return 1, nil
		}
		select {
		case <-started:
		case <-ctx.Done():
			return 0, ctx.Err()
		}
		return 1, nil
	}
	servers := []config.ServerConfig{{Name: "one"}, {Name: "two"}}
	results := checkServers(checkServersParams{Context: ctx, Probe: probe, Servers: servers, Timeout: time.Second})
	if len(results) != 2 || results[0].name != "one" || results[1].name != "two" || results[0].err != nil ||
		results[1].err != nil {
		t.Fatalf("results = %+v; want one and two successful in order", results)
	}
}

func TestCheckServersKeepsDisabledProjectionErrors(t *testing.T) {
	servers := []config.ServerConfig{
		{Name: "disabled", Enabled: new(false)},
		{
			Name:           "broken",
			Enabled:        new(false),
			ProjectionsErr: &config.SourceError{Err: errors.New("invalid projection")},
		},
	}
	probe := func(context.Context, config.ServerConfig) (int, error) {
		t.Error("disabled server was probed")
		return 0, nil
	}
	results := checkServers(
		checkServersParams{Context: t.Context(), Probe: probe, Servers: servers, Timeout: time.Second},
	)
	if len(results) != 1 || results[0].name != "broken" || results[0].err == nil {
		t.Fatalf("results = %+v; want only broken with projection error", results)
	}
}
