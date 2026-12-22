package config_test

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
	"github.com/getfusi/mini/internal/testutil"
)

func TestDefaultConfigDir_RequiresUserHome(t *testing.T) {
	if runtime.GOOS == "plan9" {
		t.Skip("Plan 9 resolves home from $home, not HOME or USERPROFILE")
	}
	t.Setenv("HOME", "")
	t.Setenv("USERPROFILE", "")

	dir, err := config.DefaultConfigDir()
	if err == nil || dir != "" || !strings.Contains(err.Error(), "resolve user home directory") {
		t.Fatalf("DefaultConfigDir() = (%q, %v), want empty path and home resolution error", dir, err)
	}
}

func mustLoadOneServer(t *testing.T, dir string) config.ServerConfig {
	t.Helper()
	_, servers := mustLoadConfig(t, dir)
	if len(servers) != 1 {
		t.Fatalf("expected 1 server, got %d", len(servers))
	}
	return servers[0]
}

func mustLoadServers(t *testing.T, dir string) config.Servers {
	t.Helper()
	servers, err := config.LoadServers(dir)
	if err != nil {
		t.Fatalf("LoadServers: %v", err)
	}
	return servers
}

func mustLoadConfig(t *testing.T, dir string) (*config.Config, []config.ServerConfig) {
	t.Helper()
	cfg, err := config.LoadMain(dir)
	if err != nil {
		t.Fatalf("LoadMain: %v", err)
	}
	servers := mustLoadServers(t, dir)
	if len(servers.Broken) > 0 {
		t.Fatalf("LoadServers: broken %+v", servers.Broken)
	}
	return cfg, servers.Loaded
}

func expectMainLoadError(t *testing.T, dir string) {
	t.Helper()
	if _, err := config.LoadMain(dir); err == nil {
		t.Fatal("expected LoadMain error")
	}
}

func expectBrokenServer(t *testing.T, dir, name string) {
	t.Helper()
	servers := mustLoadServers(t, dir)
	if !servers.IsBroken(name) {
		t.Fatalf("LoadServers: %s isn't broken; loaded %+v", name, servers.Loaded)
	}
}

func assertDefaultLoadState(t *testing.T, cfg *config.Config, servers []config.ServerConfig) {
	t.Helper()
	if len(servers) != 0 {
		t.Errorf("expected no servers, got %d", len(servers))
	}
}

func assertNameValidity(params assertNameValidityParams) {
	params.T.Helper()
	for _, name := range params.Valid {
		if !params.Match(name) {
			params.T.Errorf("expected %q to be a valid %s", name, params.Label)
		}
	}
	for _, name := range params.Invalid {
		if params.Match(name) {
			params.T.Errorf("expected %q to be an invalid %s", name, params.Label)
		}
	}
}

func TestLoadDefaults(t *testing.T) {
	dir := t.TempDir()
	cfg, servers := mustLoadConfig(t, dir)
	assertDefaultLoadState(t, cfg, servers)
}

func TestLoadMainConfig(t *testing.T) {
	dir := t.TempDir()
	fixtureConfig := config.DefaultConfig()
	fixtureConfig.LogLevel = "debug"
	configtest.WriteConfig(t, dir, fixtureConfig)

	cfg, _ := mustLoadConfig(t, dir)
	if cfg.LogLevel != "debug" {
		t.Errorf("expected debug, got %s", cfg.LogLevel)
	}
}

func TestLoad_serverNameComesFromFile(t *testing.T) {
	dir := t.TempDir()
	configtest.WriteServer(t, dir, config.ServerConfig{
		Name:    "ci",
		Command: "npx",
		Args:    []string{"-y", "@buildkite/mcp-server"},
	})
	configtest.WriteProjections(t, dir, configtest.ProjectionFile{
		ServerName: "ci",
		Tools: map[string]*config.ProjectionConfig{
			"list_builds": {
				IncludeOnly: []string{"id"},
			},
		},
	})
	_, servers := mustLoadConfig(t, dir)
	if len(servers) != 1 || servers[0].Name != "ci" {
		t.Fatalf("servers = %#v, want one named ci", servers)
	}
	if p := servers[0].Projections["list_builds"]; p == nil || len(p.IncludeOnly) != 1 {
		t.Errorf("projections = %v, want inline projections loaded", servers[0].Projections)
	}
}

func TestLoad_invalidServerFileName(t *testing.T) {
	for _, file := range []string{".yaml", "bad name!.yaml", "a.b.yaml"} {
		t.Run(file, func(t *testing.T) {
			dir := t.TempDir()
			testutil.WriteFile(t, filepath.Join(dir, "servers", file), "command: echo\n")
			servers := mustLoadServers(t, dir)
			if len(servers.Broken) != 1 || !strings.Contains(servers.Broken[0].Err.Error(), "invalid server name") {
				t.Fatalf("Broken = %+v, want an invalid server name error", servers.Broken)
			}
		})
	}
}

func TestLoadMalformedMainConfig(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, filepath.Join(dir, "config.yaml"), `not: valid: yaml: [`)
	expectMainLoadError(t, dir)
}

func TestLoadMalformedServerConfig(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, filepath.Join(dir, "servers", "bad.yaml"), `not: valid: yaml: [`)
	expectBrokenServer(t, dir, "bad")
}

func TestLoadServer_aURLWithoutTransportIsAnHTTPServer(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, filepath.Join(dir, "servers", "api.yaml"), "url: https://example.com/mcp\n")
	sc := mustLoadOneServer(t, dir)
	if !sc.IsHTTPTransport() || sc.Transport != config.TransportHTTP {
		t.Fatalf("transport = %q, want %q, as mini add --url saves it", sc.Transport, config.TransportHTTP)
	}
}

func TestLoadServer_aFileThatCannotSayHowToReachTheServerIsBroken(t *testing.T) {
	for name, tc := range map[string]struct{ file, want string }{
		"neither url nor command": {file: "tool_timeout: 10s\n", want: "has no url or command"},
		"url and command without transport": {
			file: "url: https://example.com/mcp\ncommand: npx\n", want: "has both a url and a command",
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "servers", "svc.yaml")
			testutil.WriteFile(t, path, tc.file)
			broken := mustLoadServers(t, dir).Broken
			if len(broken) != 1 || !strings.Contains(broken[0].Err.Error(), path) ||
				!strings.Contains(broken[0].Err.Error(), tc.want) {
				t.Fatalf("broken = %+v, want one error naming %s and saying it %s", broken, path, tc.want)
			}
		})
	}
}

func TestLoadMissingConfigDir_usesDefaults(t *testing.T) {
	dir := t.TempDir()
	cfg, servers := mustLoadConfig(t, dir)
	assertDefaultLoadState(t, cfg, servers)
}

func TestValidServerName(t *testing.T) {
	assertNameValidity(
		assertNameValidityParams{
			T:       t,
			Valid:   []string{"myserver", "my-server", "my_server", "MyServer123", "a", "A1_B-2"},
			Invalid: []string{"", "my server", "my.server", "my/server", "my@server", "server!", "../etc"},
			Match:   config.ValidServerName.MatchString,
			Label:   "server name",
		},
	)
}

func TestValidServerName_UnderscoresThatShadowAnotherServersTools_AreRejected(t *testing.T) {
	// Agents see server__tool and calls split at the first "__", so "notes_" and "notes" would
	// both offer notes___delete_all, and it would always reach notes.
	for _, name := range []string{"notes_", "my__server", "a___b", "x_"} {
		if config.ValidServerName.MatchString(name) {
			t.Errorf("server name %q accepted; its tools' names collide with another server's", name)
		}
	}
	for _, name := range []string{"_notes", "my_server", "a_b-c_d"} {
		if !config.ValidServerName.MatchString(name) {
			t.Errorf("server name %q rejected; it can't collide", name)
		}
	}
}

func TestValidToolName(t *testing.T) {
	assertNameValidity(
		assertNameValidityParams{
			T:       t,
			Valid:   []string{"list_issues", "get-file", "read.resource", "tool123", "a"},
			Invalid: []string{"", "my tool", "tool/name", "tool@name", "tool name!"},
			Match:   config.ValidToolName.MatchString,
			Label:   "tool name",
		},
	)
}

func TestLoadServerConfig_handshakeTimeoutParses(t *testing.T) {
	dir := t.TempDir()
	configtest.WriteServer(t, dir, config.ServerConfig{Name: "ci", Command: "mcp", HandshakeTimeout: "3s"})
	sc := mustLoadOneServer(t, dir)
	if sc.HandshakeTimeout != "3s" {
		t.Fatalf("expected handshake_timeout %q, got %q", "3s", sc.HandshakeTimeout)
	}
}

func TestLoad_invalidHandshakeTimeout(t *testing.T) {
	for _, spec := range []string{"-1s", "nonsense"} {
		t.Run(spec, func(t *testing.T) {
			dir := t.TempDir()
			configtest.WriteServer(t, dir, config.ServerConfig{Name: "ci", Command: "mcp", HandshakeTimeout: spec})
			expectBrokenServer(t, dir, "ci")
		})
	}
}

func TestLoadServerConfig_withPermissions(t *testing.T) {
	dir := t.TempDir()
	configtest.WriteServer(t, dir, config.ServerConfig{
		Name:        "ci",
		Command:     "mcp-ci",
		Permissions: &config.PermissionsConfig{Tools: map[string]config.Permission{"internalDebug": "disabled"}},
	})
	sc := mustLoadOneServer(t, dir)
	if sc.Permissions.Enables("internalDebug") || !sc.Permissions.Enables("getBuild") {
		t.Errorf("loaded permissions = %+v, want only internalDebug disabled", sc.Permissions)
	}
}

func TestLoadResponseFormat(t *testing.T) {
	t.Run("toon accepted", func(t *testing.T) {
		dir := t.TempDir()
		fixtureConfig := config.DefaultConfig()
		fixtureConfig.ResponseFormat = "toon"
		configtest.WriteConfig(t, dir, fixtureConfig)

		cfg, _ := mustLoadConfig(t, dir)
		if cfg.ResponseFormat != "toon" {
			t.Errorf("expected toon, got %q", cfg.ResponseFormat)
		}
	})
	t.Run("mini rejected naming toon as the replacement", func(t *testing.T) {
		dir := t.TempDir()
		fixtureConfig := config.DefaultConfig()
		fixtureConfig.ResponseFormat = "mini"
		configtest.WriteConfig(t, dir, fixtureConfig)

		_, err := config.LoadMain(dir)
		if err == nil || !strings.Contains(err.Error(), "toon") {
			t.Fatalf("expected error naming toon as the replacement, got %v", err)
		}
	})
	t.Run("unknown format rejected", func(t *testing.T) {
		dir := t.TempDir()
		fixtureConfig := config.DefaultConfig()
		fixtureConfig.ResponseFormat = "xml"
		configtest.WriteConfig(t, dir, fixtureConfig)

		expectMainLoadError(t, dir)
	})
}

func TestValidResponseFormat(t *testing.T) {
	for _, format := range []config.ResponseFormat{"", "json", "toon"} {
		if err := config.ValidResponseFormat(format); err != nil {
			t.Errorf("ValidResponseFormat(%q) = %v, want nil", format, err)
		}
	}
	if err := config.ValidResponseFormat("mini"); err == nil || !strings.Contains(err.Error(), "toon") {
		t.Errorf("ValidResponseFormat(\"mini\") = %v, want error naming toon", err)
	}
	if err := config.ValidResponseFormat("xml"); err == nil {
		t.Error("ValidResponseFormat(\"xml\") = nil, want error")
	}
}

func TestEffectiveFormat(t *testing.T) {
	cases := []struct {
		name                               string
		explicit, projection, global, want config.ResponseFormat
	}{
		{
			name:       "explicit wins over all",
			explicit:   config.FormatToon,
			projection: config.FormatJSON,
			global:     "",
			want:       config.FormatToon,
		},
		{
			name:       "projection when no explicit",
			explicit:   "",
			projection: config.FormatToon,
			global:     config.FormatJSON,
			want:       config.FormatToon,
		},
		{
			name:       "global when no explicit or projection",
			explicit:   "",
			projection: "",
			global:     config.FormatToon,
			want:       config.FormatToon,
		},
		{name: "json default when all empty", explicit: "", projection: "", global: "", want: config.FormatJSON},
		{
			name:       "explicit json beats toon projection",
			explicit:   config.FormatJSON,
			projection: config.FormatToon,
			global:     config.FormatToon,
			want:       config.FormatJSON,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := config.EffectiveFormat(tc.explicit, tc.projection, tc.global)
			if got != tc.want {
				t.Errorf(
					"EffectiveFormat(%q, %q, %q) = %q, want %q",
					tc.explicit,
					tc.projection,
					tc.global,
					got,
					tc.want,
				)
			}
		})
	}
}

type assertNameValidityParams struct {
	T       *testing.T
	Valid   []string
	Invalid []string
	Match   func(string) bool
	Label   string
}

func TestLoadServers_settingsMiniDoesNotKnow_breakOnlyTheirServerAndNameTheirLines(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "servers", "svc.yaml")
	testutil.WriteFile(t, path, "<<: {inherited: true}\ncommand: echo\ntool_timeot: 5s\n"+
		strings.Repeat("# note\n", 6)+"auth: {token:SECRET, header:SECRET}\n")
	testutil.WriteFile(t, filepath.Join(dir, "servers", "good.yaml"), "command: echo\n")

	servers, err := config.LoadServers(dir)

	if err != nil || !servers.IsEnabled("good") || len(servers.Broken) != 1 {
		t.Fatalf("LoadServers = %+v, %v; want good loaded and only svc broken", servers, err)
	}
	want := path + ": unknown setting on lines 1, 3 and 10; fix the spelling or delete it"
	if got := servers.Broken[0].Err.Error(); got != want {
		t.Errorf("error = %q, want %q", got, want)
	}
}

func TestValidateServerFile_aTokenTypedInTheWrongPlaceIsNotRepeated(t *testing.T) {
	const path = "/cfg/servers/svc.yaml"
	cases := map[string]struct{ settings, want string }{
		"in header names": {
			"headers:\n  X-Good: a\n  X-Bad:SECRET: b\n  Y-Bad:SECRET: c\n  X Api Key: d\n",
			path + ": invalid header name on lines 4, 5 and 6; use a name like X-API-Key, then a colon and a space",
		},
		"in auth.header": {
			"auth: {type: apikey, header: 'X-Key: SECRET', token: x}\n",
			path + ": auth.header must be only a header's name, like X-API-Key",
		},
		"in a key that is there twice": {
			"headers: {X-Key:SECRET, X-Key:SECRET}\n",
			path + ": line 2 repeats a setting from line 2; delete one",
		},
		"in new_tools": {
			"permissions: {new_tools: SECRET}\n",
			"invalid permissions in " + path + ": new_tools must be enabled or disabled",
		},
		"in a tool's permission": {
			"permissions: {tools: {get: SECRET}}\n",
			"invalid permissions in " + path + ": tools.get must be enabled or disabled",
		},
		"in a permission's tool name": {
			"permissions: {tools: {get:SECRET}}\n",
			"invalid permissions in " + path + ": each line under tools must be a tool name, a colon, a space and enabled",
		},
		"in a timeout": {
			"tool_timeout: SECRET\n",
			"invalid tool_timeout in " + path + ": use a number and a unit, like 30s or 5m, or 0 for no limit",
		},
		"in a projection option": {
			"projections: {get: {exclude:SECRET}}\n",
			path + ": projection get: unknown projection option on line 2; options are alias, exclude,",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			err := config.ValidateServerFile(path, []byte("url: https://x.test\n"+tc.settings))
			if err == nil || !strings.HasPrefix(err.Error(), tc.want) || strings.Contains(err.Error(), "SECRET") {
				t.Errorf("error = %v, want it to start with %q and not hold SECRET", err, tc.want)
			}
		})
	}
}

func TestValidateServerFile_mistakesInHowItIsWrittenSayHowToFixThem(t *testing.T) {
	const (
		path        = "/cfg/servers/svc.yaml"
		eachSetting = "; write each setting as a name, a colon, a space and a value"
		unclosed    = "; check for a missing quote, comma, ] or }"
		spacing     = "; check its spaces, and put quotes around a value that starts with a symbol"
	)
	cases := map[string]struct{ settings, want string }{
		"no space, alone": {"headers:\n  Auth:SECRET\n", "mistake on or near line 3" + eachSetting},
		"no space, before a line": {
			"headers:\n  Auth:SECRET\n  X: a\n",
			"mistake on or near line 4" + eachSetting,
		},
		"no space, after a line": {
			"headers:\n  X: a\n  Auth:SECRET\n",
			"mistake on or near line 4" + eachSetting,
		},
		"= for a colon":        {"headers:\n  Auth=SECRET\n", "mistake on or near line 3" + eachSetting},
		"a list of settings":   {"headers:\n  - Auth: SECRET\n", "line 3 can't be a list" + eachSetting},
		"one value for a list": {"args: SECRET\n", "line 2 must be a list, like [a, b]"},
		"a word for true or false": {
			"enabled: SECRET\n",
			"the value on line 2 isn't one this setting takes; fix it or delete the setting",
		},
		"a setting twice": {
			"tool_timeout: 5s\ntool_timeout: 9s\n",
			"line 3 repeats a setting from line 2; delete one",
		},
		"an unclosed [": {
			"args: [a, SECRET\ntool_timeout: 5s\n",
			"mistake on or near line 2" + unclosed,
		},
		"an unclosed quote": {"headers:\n  Auth: \"SECRET\n", "mistake on or near line 3" + unclosed},
		"a tab":             {"headers:\n\tAuth: SECRET\n", "line 3 is indented with a tab; use spaces"},
		"a tab the parser finds early": {
			"headers:\n  X: a\n\tAuth: SECRET\n",
			"line 4 is indented with a tab; use spaces",
		},
		"a value that starts with @": {"args: @SECRET\n\t\n", "mistake on or near line 2" + spacing},
		"a value that starts with *": {"tool_timeout: *SECRET\n", "mistake in the file" + spacing},
		"uneven indentation":         {"headers:\n    X: a\n  Auth: SECRET\n", "mistake on or near line 4" + spacing},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			err := config.ValidateServerFile(path, []byte("command: echo\n"+tc.settings))
			if want := path + ": " + tc.want; err == nil || err.Error() != want {
				t.Errorf("error = %v, want %q", err, want)
			}
		})
	}
}
