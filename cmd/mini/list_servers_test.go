package main

import (
	"bytes"
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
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

func TestPrintTerminalStatus_aServerSlowerThanAnyDefault_isWaitedFor(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		answersAfterAnHour := func(ctx context.Context, _ config.ServerConfig) (int, error) {
			select {
			case <-time.After(time.Hour):
				return 1, nil
			case <-ctx.Done():
				return 0, ctx.Err()
			}
		}
		servers := config.Servers{Loaded: []config.ServerConfig{{Name: "slow", HandshakeTimeout: "2h"}}}
		var out bytes.Buffer

		failed, err := printTerminalStatus(&out, servers, func(context.Context) probeFunc { return answersAfterAnHour })

		got := strings.Join(strings.Fields(out.String()), " ")
		if err != nil || failed || !strings.Contains(got, "slow stdio ok 1") {
			t.Errorf("failed = %v, err = %v, printed:\n%s\nwant slow ok: only its own handshake_timeout limits it",
				failed, err, out.String())
		}
	})
}

func TestRunStatus_aHungServer_saysWhichTimeoutToRaiseBesideAHealthyRow(t *testing.T) {
	dir := t.TempDir()
	release := make(chan struct{})
	hung := testutil.Serve(t, func(http.ResponseWriter, *http.Request) { <-release })
	t.Cleanup(func() { close(release) })
	configtest.WriteServer(t, dir, config.ServerConfig{
		Name: "hung", Transport: "http", URL: hung.URL, HandshakeTimeout: "200ms",
	})
	healthy := mcptest.NewHTTP(t, mcptest.Upstream{Tools: []mcptest.Tool{{Name: "get_item"}}})
	configtest.WriteServer(t, dir, config.ServerConfig{Name: "healthy", Transport: "http", URL: healthy.URL})
	var out bytes.Buffer

	err := runStatus(dir, &out)

	got := strings.Join(strings.Fields(out.String()), " ")
	advice := "no reply within handshake_timeout (200ms); raise handshake_timeout in " + config.ServerPath(dir, "hung")
	if err == nil || !strings.Contains(got, advice) || !strings.Contains(got, "healthy http ok 1") {
		t.Errorf("status = %v, printed:\n%s\nwant a failure, %q and healthy ok", err, out.String(), advice)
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

func TestRunStatus_aTrimmingMistake_saysWhereItIsAndWhyInOneRow(t *testing.T) {
	const options = "options are alias, exclude, format, include_only, list_limits, strip_markup, text_limits"
	const listAdvice = "write each item on its own line after a dash, like - value, or - NAME=value in env"
	for name, tc := range map[string]struct{ rules, want string }{
		"unknown option": {
			"  get_item:\n    exlude: [id]\n",
			"fix the get_item rule on line 4 of svc.yaml: unknown projection option on line 5; " + options,
		},
		"a missing space makes a secret part of an option's name": {
			"  get_item: {exclude:SECRET}\n",
			"fix the get_item rule on line 4 of svc.yaml: unknown projection option on line 4; " + options,
		},
		"a secret typed as a value": {
			"  get_item: {format: SECRET}\n",
			"fix the get_item rule on line 4 of svc.yaml: format: must be json or toon",
		},
		"wrong type": {
			"  get_item:\n    include_only: 5\n",
			"fix the get_item rule on line 4 of svc.yaml: line 5 must be a list; " + listAdvice,
		},
		"merged rule, whose own line isn't known": {
			"  <<: {get_item: {include_only: 5}}\n",
			"fix the get_item rule in svc.yaml: line 4 must be a list; " + listAdvice,
		},
		"the same rule twice": {
			"  get_item: {}\n  get_item: {}\n",
			"fix them on line 3 of svc.yaml: line 5 repeats a setting from line 4; delete one",
		},
		"a list instead of rules by name": {
			"  - exclude: [id]\n",
			"fix them on line 3 of svc.yaml: projections must list rules by tool name",
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			server := "command: echo\nenabled: false\nprojections:\n" + tc.rules
			testutil.WriteFile(t, config.ServerPath(dir, "svc"), server)
			var out bytes.Buffer

			err := runStatus(dir, &out)

			want := "svc stdio disabled; warning: trimming rules have a mistake; " + tc.want + " -"
			rows := strings.Split(out.String(), "\n")
			if err == nil || len(rows) < 2 || strings.Join(strings.Fields(rows[1]), " ") != want {
				t.Errorf("status = %v, printed:\n%s\nwant a failure and the row %q", err, out.String(), want)
			}
		})
	}
}
