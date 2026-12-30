package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
	"github.com/getfusi/mini/internal/mcptest"
	"github.com/getfusi/mini/internal/testutil"
)

func runAdd(configDir string, args []string, out *bytes.Buffer) error {
	cmd := newAddCmd(&rootOptions{configDir: configDir})
	cmd.SetArgs(args)
	cmd.SetOut(out)
	cmd.SetErr(out)
	return cmd.Execute()
}

func TestRunAdd(t *testing.T) {
	t.Run("a name with neither a URL nor a command is a usage error, not a crash", func(t *testing.T) {
		dir := t.TempDir()
		if err := addNamedServer(
			dir,
			serverFlags{name: "svc"},
			&bytes.Buffer{},
		); err == nil ||
			!strings.Contains(err.Error(), "provide --url or a command") {
			t.Fatalf("addNamedServer = %v, want the usage error", err)
		}
		if _, err := os.Stat(filepath.Join(dir, "servers", "svc.yaml")); err == nil {
			t.Error("servers/svc.yaml was written for a server with no URL or command")
		}
	})

	t.Run("stdio command creates server file", func(t *testing.T) {
		dir := t.TempDir()
		var out bytes.Buffer
		if err := runAdd(dir, []string{"gh", "--", "npx", "-y", "server-github"}, &out); err != nil {
			t.Fatalf("runAdd: %v", err)
		}
		var sc config.ServerConfig
		readServerYAML(readServerYAMLParams{T: t, ConfigDir: dir, Name: "gh", Out: &sc})
		if sc.Command != "npx" {
			t.Errorf("Command = %q, want 'npx'", sc.Command)
		}
		if len(sc.Args) != 2 || sc.Args[0] != "-y" {
			t.Errorf("Args = %v, want [-y server-github]", sc.Args)
		}
	})

	t.Run("a command that runs mini itself is refused and nothing is saved", func(t *testing.T) {
		dir := t.TempDir()
		err := runAdd(dir, []string{"self", "--", "mini", "connect"}, &bytes.Buffer{})
		if err == nil || !strings.Contains(err.Error(), "runs mini itself") {
			t.Fatalf("runAdd = %v, want the refusal", err)
		}
		if _, statErr := os.Stat(filepath.Join(dir, "servers", "self.yaml")); statErr == nil {
			t.Error("servers/self.yaml was written for a server that runs mini")
		}
	})

	t.Run("reports the server file and bundled projection it wrote", func(t *testing.T) {
		dir := t.TempDir()
		var out bytes.Buffer
		if err := runAdd(dir, []string{"gh", "--", "npx", "-y", "server-github"}, &out); err != nil {
			t.Fatalf("runAdd: %v", err)
		}
		printed := out.String()
		serverPath := filepath.Join(dir, "servers", "gh.yaml")
		for _, want := range []string{
			"added gh → " + serverPath + " (with default projections)",
		} {
			if !strings.Contains(printed, want) {
				t.Errorf("output %q is missing %q", printed, want)
			}
		}
	})

	t.Run("stdio child flags are stored unchanged", func(t *testing.T) {
		dir := t.TempDir()
		args := []string{"svc", "--", "/usr/bin/printf", "-h", "--config", "child-value"}
		if err := runAdd(dir, args, &bytes.Buffer{}); err != nil {
			t.Fatalf("runAdd: %v", err)
		}
		var sc config.ServerConfig
		readServerYAML(readServerYAMLParams{T: t, ConfigDir: dir, Name: "svc", Out: &sc})
		want := []string{"-h", "--config", "child-value"}
		if !slices.Equal(sc.Args, want) {
			t.Errorf("Args = %v, want %v", sc.Args, want)
		}
	})

	t.Run("--url flag creates http server", func(t *testing.T) {
		mcpSrv := mcptest.NewHTTP(t, mcptest.Upstream{})
		dir := t.TempDir()
		var out bytes.Buffer
		if err := runAdd(dir, []string{"gh", "--url", mcpSrv.URL}, &out); err != nil {
			t.Fatalf("runAdd: %v", err)
		}
		var sc config.ServerConfig
		readServerYAML(readServerYAMLParams{T: t, ConfigDir: dir, Name: "gh", Out: &sc})
		if sc.Transport != "http" {
			t.Errorf("Transport = %q, want 'http'", sc.Transport)
		}
		if sc.URL != mcpSrv.URL {
			t.Errorf("URL = %q, want %q", sc.URL, mcpSrv.URL)
		}
		if !strings.Contains(out.String(), "connected to gh") {
			t.Errorf("output = %q, want it to mention a successful connect", out.String())
		}
	})

	for name, tc := range map[string]struct{ host, wantLookup string }{
		"a non-ASCII host connects":                         {"b\u00fccher.example", "xn--bcher-kva.example"},
		"a host that lowercases to a vendor's gets no auth": {"mcp.l\u0130near.app", "mcp.xn--linear-qyd.app"},
	} {
		t.Run(name, func(t *testing.T) {
			dns := testutil.UseLocalDNS(t)
			upstream := mcptest.NewHTTP(t, mcptest.Upstream{})
			dir, out := t.TempDir(), bytes.Buffer{}

			err := runAdd(dir, []string{"svc", "--url", strings.Replace(upstream.URL, "127.0.0.1", tc.host, 1)}, &out)

			if err != nil || !strings.Contains(out.String(), "connected to svc") {
				t.Errorf("runAdd = %v, output %q; want it to connect", err, out.String())
			}
			if saved, err := config.LoadServer(dir, "svc"); err != nil || saved.Auth != nil {
				t.Errorf("saved auth = %+v, %v; want none", saved.Auth, err)
			}
			if asked := dns.Asked(); !slices.Equal(asked, []string{tc.wantLookup}) {
				t.Errorf("looked up %v, want only %s", asked, tc.wantLookup)
			}
		})
	}

	t.Run("connect failure unrelated to auth reports a plain note", func(t *testing.T) {
		mcpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
		unreachableURL := mcpSrv.URL
		mcpSrv.Close()

		dir := t.TempDir()
		var out bytes.Buffer
		if err := runAdd(dir, []string{"gh", "--url", unreachableURL}, &out); err != nil {
			t.Fatalf("runAdd: %v", err)
		}
		want := "note: couldn't connect to gh yet. Nothing is answering at " + unreachableURL + ". Check the URL, or start the server.\n" +
			"mini keeps it and retries; `mini status` checks it again."
		if !strings.Contains(out.String(), want) {
			t.Errorf("output = %q, want the note to say why in one sentence:\n%s", out.String(), want)
		}
		if strings.Contains(out.String(), "OAuth") {
			t.Errorf("output = %q, a non-OAuth connect failure should never mention OAuth", out.String())
		}
	})

	t.Run("a URL that isn't http or https is refused before it is saved", func(t *testing.T) {
		for _, bad := range []string{"ftp://mcp.example.test/mcp", "mcp.example.test/mcp", "https://"} {
			dir := t.TempDir()
			err := runAdd(dir, []string{"gh", "--url", bad}, &bytes.Buffer{})
			if err == nil ||
				!strings.Contains(err.Error(), "isn't a web address: a server's URL starts with https:// or http://") {
				t.Errorf("runAdd(%q) error = %v, want it to say the URL isn't a web address", bad, err)
			}
			if configtest.ServerSaved(t, dir, "gh") {
				t.Errorf("runAdd(%q) saved the server; a bad URL must not be written", bad)
			}
		}
	})

	t.Run("--no-connect skips the connectivity probe", func(t *testing.T) {
		hit := false
		mcpSrv := testutil.Serve(t, func(w http.ResponseWriter, r *http.Request) {
			hit = true
			w.WriteHeader(http.StatusUnauthorized)
		})

		dir := t.TempDir()
		var out bytes.Buffer
		if err := runAdd(dir, []string{"gh", "--url", mcpSrv.URL, "--no-connect"}, &out); err != nil {
			t.Fatalf("runAdd: %v", err)
		}
		if hit {
			t.Error("--no-connect should skip the connectivity probe, but the server received a request")
		}
		if strings.Contains(out.String(), "connected") || strings.Contains(out.String(), "OAuth") {
			t.Errorf("output = %q, --no-connect should produce no connect/auth messages", out.String())
		}
	})

	t.Run("--header flag is stored", func(t *testing.T) {
		dir := t.TempDir()
		var out bytes.Buffer
		args := []string{"svc", "--url", "https://example.com", "--header", "Authorization=Bearer tok", "--no-connect"}
		if err := runAdd(dir, args, &out); err != nil {
			t.Fatalf("runAdd: %v", err)
		}
		var sc config.ServerConfig
		readServerYAML(readServerYAMLParams{T: t, ConfigDir: dir, Name: "svc", Out: &sc})
		if sc.Headers["Authorization"] != "Bearer tok" {
			t.Errorf("Header Authorization = %q, want 'Bearer tok'", sc.Headers["Authorization"])
		}
	})

	t.Run("a header using a variable this terminal lacks warns once, saying a profile variable needs a restart",
		func(t *testing.T) {
			dir := t.TempDir()
			out := addWithHeader(t, dir, "Authorization=Bearer ${MINI_TEST_NEVER_SET}")
			want := "warning: headers.Authorization: MINI_TEST_NEVER_SET isn't set in this terminal. " +
				"If it's in your shell profile, run `mini daemon restart`, since mini reads the profile only when " +
				"it starts; otherwise, export MINI_TEST_NEVER_SET and run `mini daemon restart`, or write it into " +
				config.ServerPath(dir, "svc")
			if strings.Count(out, "MINI_TEST_NEVER_SET isn't set") != 1 || !strings.Contains(out, want) {
				t.Errorf("output = %q, want %q once", out, want)
			}
		})

	t.Run("a header using two variables this terminal lacks names both in the plural", func(t *testing.T) {
		dir := t.TempDir()
		out := addWithHeader(t, dir, "Authorization=${MINI_TEST_NEVER_A} ${MINI_TEST_NEVER_B}")
		want := "MINI_TEST_NEVER_A, MINI_TEST_NEVER_B aren't set in this terminal. If they're in your shell profile"
		if !strings.Contains(out, want) || !strings.Contains(out, "or write them into") {
			t.Errorf("output = %q, want %q and \"or write them into\"", out, want)
		}
	})

	t.Run("a --header that isn't NAME=VALUE is refused with the right form, its value unshown", func(t *testing.T) {
		for header, want := range map[string]string{
			"Authorization: Bearer secret-tok": "write it as --header 'Authorization=VALUE'",
			"Authorization:Bearer abc==":       "write it as --header 'Authorization=VALUE'",
			"X-API-Key: secret-tok":            "write it as --header 'X-API-Key=VALUE'",
			"secretuser:hunter2":               "--header takes NAME=VALUE, as in --header 'Authorization=Bearer TOKEN'",
			"john-doe:hunter2":                 "--header takes NAME=VALUE, as in --header 'Authorization=Bearer TOKEN'",
			"ghp_secret-tok":                   "--header takes NAME=VALUE, as in --header 'Authorization=Bearer TOKEN'",
			"=secret-tok":                      "--header takes NAME=VALUE, as in --header 'Authorization=Bearer TOKEN'",
			"Bad Name=secret-tok":              "--header takes NAME=VALUE, as in --header 'Authorization=Bearer TOKEN'",
		} {
			dir := t.TempDir()
			err := runAdd(dir, []string{"svc", "--url", "https://example.com", "--header", header}, &bytes.Buffer{})
			if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "secret") ||
				exitCodeFor(err) != 2 {
				t.Errorf("--header %q: err %v, want a usage error saying %q without the value", header, err, want)
			}
			if _, statErr := os.Stat(config.ServerPath(dir, "svc")); statErr == nil {
				t.Errorf("--header %q: svc.yaml was written", header)
			}
		}
	})

	t.Run("--header with an empty value is kept", func(t *testing.T) {
		dir := t.TempDir()
		if err := runAdd(dir, []string{"svc", "--url", "https://example.com", "--header", "X-Empty=", "--no-connect"},
			&bytes.Buffer{}); err != nil {
			t.Fatalf("runAdd: %v", err)
		}
		var sc config.ServerConfig
		readServerYAML(readServerYAMLParams{T: t, ConfigDir: dir, Name: "svc", Out: &sc})
		if value, saved := sc.Headers["X-Empty"]; !saved || value != "" {
			t.Errorf("headers = %v, want X-Empty saved with an empty value", sc.Headers)
		}
	})

	t.Run("--header suppresses auto-authorize even for a bundled-vendor URL", func(t *testing.T) {
		dir := t.TempDir()
		var out bytes.Buffer
		args := []string{"svc", "--url", "https://slack.com/mcp", "--header", "Authorization=Bearer xoxb-test"}
		if err := runAdd(dir, args, &out); err != nil {
			t.Fatalf("runAdd: %v", err)
		}
		if strings.Contains(out.String(), "OAuth") {
			t.Errorf(
				"output = %q, an explicit --header should suppress the automatic OAuth flow for a known vendor",
				out.String(),
			)
		}
	})

	t.Run("auto-authorize failure does not exit the process", func(t *testing.T) {
		oauthSrv := testutil.Serve(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("WWW-Authenticate", "Bearer")
			w.WriteHeader(http.StatusUnauthorized)
		})

		dir := t.TempDir()
		var out bytes.Buffer
		if err := runAdd(dir, []string{"myserver", "--url", oauthSrv.URL}, &out); err != nil {
			t.Fatalf("runAdd: %v", err)
		}
		if !strings.Contains(out.String(), "needs a login") {
			t.Errorf("output = %q, want it to mention OAuth is required", out.String())
		}
		if !strings.Contains(out.String(), "To log in again, run:\n    mini login myserver") {
			t.Errorf("output = %q, want a graceful failure message pointing at manual retry", out.String())
		}
		var sc config.ServerConfig
		readServerYAML(readServerYAMLParams{T: t, ConfigDir: dir, Name: "myserver", Out: &sc})
		if sc.URL != oauthSrv.URL {
			t.Errorf("URL = %q, server config should still have been written despite auto-authorize failing", sc.URL)
		}
	})

	t.Run("warns that the server's projections are skipped when inline projections fail to load", func(t *testing.T) {
		dir := t.TempDir()
		configtest.WriteServer(t, dir, config.ServerConfig{Name: "svc", Transport: "http", URL: "https://example.com"})
		configtest.WriteServer(
			t,
			dir,
			config.ServerConfig{
				Name:        "svc",
				Transport:   "http",
				URL:         "https://example.com",
				Projections: map[string]*config.ProjectionConfig{"list": {Format: "invalid"}},
			},
		)

		var out bytes.Buffer
		connectAndAuthorizeIfNeeded(dir, "svc", &out)
		if !strings.Contains(out.String(), "warning: skipping the projections of server svc") {
			t.Errorf("output = %q, want a warning that svc's projections are skipped", out.String())
		}
	})

	t.Run("missing name returns error", func(t *testing.T) {
		dir := t.TempDir()
		err := runAdd(dir, []string{}, &bytes.Buffer{})
		if err == nil {
			t.Fatal("expected error when no name given")
		}
	})

	t.Run("name but no url and no command returns error", func(t *testing.T) {
		dir := t.TempDir()
		err := runAdd(dir, []string{"myserver"}, &bytes.Buffer{})
		if err == nil {
			t.Fatal("expected error when no url or command given")
		}
	})

	t.Run("invalid server name returns error", func(t *testing.T) {
		dir := t.TempDir()
		err := runAdd(dir, []string{"bad name!", "--", "npx"}, &bytes.Buffer{})
		if err == nil {
			t.Fatal("expected error for invalid server name")
		}
	})

	t.Run("a configured name is refused with how to replace it, and its file is untouched", func(t *testing.T) {
		dir := t.TempDir()
		if err := runAdd(dir, []string{"svc", "--", "original"}, &bytes.Buffer{}); err != nil {
			t.Fatal(err)
		}
		before := string(testutil.ReadFile(t, filepath.Join(dir, "servers", "svc.yaml")))

		err := runAdd(dir, []string{"svc", "--", "replacement"}, &bytes.Buffer{})

		testutil.ErrorContains(t, err, "a server named svc already exists; remove it with `mini rm svc`")
		if after := string(testutil.ReadFile(t, filepath.Join(dir, "servers", "svc.yaml"))); after != before {
			t.Errorf("svc.yaml changed from %q to %q", before, after)
		}
	})

	t.Run("url and stdio command return error", func(t *testing.T) {
		err := runAdd(t.TempDir(), []string{"svc", "--url", "https://example.com", "--", "command"}, &bytes.Buffer{})
		if err == nil {
			t.Fatal("expected error for mixed HTTP and stdio modes")
		}
	})
}

func TestConnectAndAuthorizeIfNeeded_onlyStaticAuthSkipsLogin(t *testing.T) {
	// OAuth discovery's SSRF check rejects loopback URLs, so a login stops before any browser opens.
	loopback := testutil.Serve(t, http.NotFound)
	tests := []struct {
		name      string
		headers   map[string]string
		wantLogin bool
	}{
		{"unrelated header still logs in", map[string]string{"X-Tenant": "acme"}, true},
		{"static auth header skips login", map[string]string{"Authorization": "Bearer static-token"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			configtest.WriteServer(t, dir, config.ServerConfig{
				Name:      "svc",
				Transport: "http",
				URL:       loopback.URL,
				Headers:   tt.headers,
				Auth: &config.AuthConfig{
					Type: config.AuthTypeOAuth2,
				},
			})
			var out bytes.Buffer
			connectAndAuthorizeIfNeeded(dir, "svc", &out)
			if got := strings.Contains(out.String(), "needs a login"); got != tt.wantLogin {
				t.Errorf("login attempted = %v, want %v; output = %q", got, tt.wantLogin, out.String())
			}
		})
	}
}

func TestConnectAndAuthorizeIfNeeded_gitHubGoesStraightToAddingAToken(t *testing.T) {
	dir := t.TempDir()
	configtest.WriteServer(t, dir, config.ServerConfig{
		Name: "github", Transport: "http", URL: "https://api.githubcopilot.com/mcp/",
		Auth: &config.AuthConfig{Type: config.AuthTypeOAuth2},
	})
	var out bytes.Buffer

	connectAndAuthorizeIfNeeded(dir, "github", &out)

	want := "github needs a token; add it to " + config.ServerPath(dir, "github") +
		" as https://mini.getfusi.com/docs/logins/#tokens-and-api-keys shows\n"
	if out.String() != want {
		t.Errorf("output = %q, want only %q", out.String(), want)
	}
}

func TestRunRemove(t *testing.T) {
	t.Run("removes existing server", func(t *testing.T) {
		dir := t.TempDir()
		var out bytes.Buffer
		runAdd(dir, []string{"myserver", "--", "run"}, &out) //nolint:errcheck
		out.Reset()

		if err := runRemove(dir, []string{"myserver"}, &out); err != nil {
			t.Fatalf("runRemove: %v", err)
		}
		if _, err := os.Stat(filepath.Join(dir, "servers", "myserver.yaml")); err == nil {
			t.Fatal("server file still exists after remove")
		}
		if !strings.Contains(out.String(), "removed myserver") {
			t.Errorf("output = %q, want 'removed myserver'", out.String())
		}
	})

	t.Run("no args returns error", func(t *testing.T) {
		dir := t.TempDir()
		if err := runRemove(dir, []string{}, &bytes.Buffer{}); err == nil {
			t.Fatal("expected error when no name given")
		}
	})

	t.Run("an unknown name says so as mini config does", func(t *testing.T) {
		dir := t.TempDir()
		err := runRemove(dir, []string{"ghost"}, &bytes.Buffer{})
		want := `no server named "ghost"; run "mini ls" to see your servers`
		if err == nil || err.Error() != want {
			t.Fatalf("runRemove(ghost) error = %v, want %q", err, want)
		}
	})
}

func readServerYAML(params readServerYAMLParams) {
	params.T.Helper()
	path := filepath.Join(params.ConfigDir, "servers", params.Name+".yaml")
	data := testutil.ReadFile(params.T, path)
	if err := yaml.Unmarshal(data, params.Out); err != nil {
		params.T.Fatalf("yaml.Unmarshal: %v", err)
	}
}

type readServerYAMLParams struct {
	T         *testing.T
	ConfigDir string
	Name      string
	Out       any
}

func addWithHeader(t *testing.T, dir, header string) string {
	t.Helper()
	var out bytes.Buffer
	if err := runAdd(dir, []string{"svc", "--url", "https://example.com", "--header", header}, &out); err != nil {
		t.Fatalf("runAdd: %v", err)
	}
	return out.String()
}

func TestServerNames_areCaseInsensitive(t *testing.T) {
	t.Run("a new server is saved in lowercase", func(t *testing.T) {
		dir := t.TempDir()

		if err := runAdd(dir, []string{"GitHub", "--", "run"}, &bytes.Buffer{}); err != nil {
			t.Fatal(err)
		}

		testutil.ReadFile(t, filepath.Join(dir, "servers", "github.yaml"))
	})

	t.Run("adding a name that matches an existing server in any case is refused, naming it", func(t *testing.T) {
		dir := t.TempDir()
		configtest.WriteServer(t, dir, config.ServerConfig{Name: "GitHub", Command: "run"})

		err := runAdd(dir, []string{"github", "--", "run"}, &bytes.Buffer{})

		testutil.ErrorContains(t, err, "a server named GitHub already exists; remove it with `mini rm GitHub`")
	})

	t.Run("rm finds a mixed-case server by any case", func(t *testing.T) {
		dir := t.TempDir()
		configtest.WriteServer(t, dir, config.ServerConfig{Name: "GitHub", Command: "run"})

		if err := runRemove(dir, []string{"github"}, &bytes.Buffer{}); err != nil {
			t.Fatalf("runRemove(github): %v", err)
		}
		if _, err := os.Stat(filepath.Join(dir, "servers", "GitHub.yaml")); err == nil {
			t.Error("GitHub.yaml is still there")
		}
	})

	t.Run("loading for auth, call and ls finds a mixed-case server by any case", func(t *testing.T) {
		dir := t.TempDir()
		configtest.WriteServer(t, dir, config.ServerConfig{Name: "GitHub", Command: "run"})

		_, sc, err := loadOneServer(dir, "GITHUB", &bytes.Buffer{})

		if err != nil || sc.Name != "GitHub" {
			t.Errorf("loadOneServer(GITHUB) = %+v, %v; want GitHub", sc, err)
		}
	})
}
