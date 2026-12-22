package agents

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/getfusi/mini/internal/config"
)

func TestCodexReader(t *testing.T) {
	tests := []readerCase{
		{
			name:   "codex stdio entry",
			file:   "config.toml",
			config: "[mcp_servers.s]\ncommand = \"npx\"\nargs = [\"-y\", \"server-github\"]\nenv = { TOKEN = \"synthetic\" }\n",
			want: Server{
				Config: config.ServerConfig{
					Name:    "s",
					Command: "npx",
					Args:    []string{"-y", "server-github"},
					Env:     []string{"TOKEN=synthetic"},
				},
			},
		},
		{
			name:   "codex http headers, env headers and bearer token variable",
			file:   "config.toml",
			config: "[mcp_servers.s]\nurl = \"https://example.com/mcp\"\nhttp_headers = { X-Team = \"core\" }\nenv_http_headers = { X-Key = \"MINI_TEST_SET_KEY\", X-Optional = \"MINI_TEST_UNSET_KEY\" }\nbearer_token_env_var = \"EXAMPLE_TOKEN\"\n",
			want: Server{Config: remote("s", "https://example.com/mcp", map[string]string{
				"X-Team":        "core",
				"X-Key":         "${MINI_TEST_SET_KEY}",
				"X-Optional":    "${MINI_TEST_UNSET_KEY}",
				"Authorization": "Bearer ${EXAMPLE_TOKEN}",
			})},
		},
		{
			name: "codex env and bearer headers replace a static header whatever its case",
			file: "config.toml",
			config: "[mcp_servers.s]\nurl = \"https://example.com/mcp\"\nhttp_headers = { authorization = \"Bearer old\", x-key = \"old\" }\n" +
				"env_http_headers = { X-Key = \"MINI_TEST_SET_KEY\" }\nbearer_token_env_var = \"TOKEN_VAR\"\n",
			want: Server{
				Config: remote(
					"s",
					"https://example.com/mcp",
					map[string]string{"X-Key": "${MINI_TEST_SET_KEY}", "Authorization": "Bearer ${TOKEN_VAR}"},
				),
			},
		},
		{
			name: "codex keeps a static header whatever its case while its env override is unset", file: "config.toml",
			config: "[mcp_servers.s]\nurl = \"https://example.com/mcp\"\nhttp_headers = { x-team = \"default\" }\n" +
				"env_http_headers = { X-Team = \"MINI_TEST_UNSET_KEY\" }\n",
			want: Server{
				Config:           remote("s", "https://example.com/mcp", map[string]string{"x-team": "default"}),
				UnusedEnvHeaders: map[string]string{"X-Team": "MINI_TEST_UNSET_KEY"},
			},
		},
		{
			name:   "codex auth settings are dropped and named",
			file:   "config.toml",
			config: "[mcp_servers.s]\nurl = \"https://example.com/mcp\"\nscopes = [\"read\"]\noauth = { client_id = \"synthetic\" }\n",
			want: Server{
				Config:             remote("s", "https://example.com/mcp", nil),
				IgnoredRunSettings: []string{"oauth", "scopes"},
			},
		},
		{
			name:   "codex header helpers are dropped and named",
			file:   "config.toml",
			config: "[mcp_servers.s]\nurl = \"https://example.com/mcp\"\nhttp_headers_helper = \"get-token\"\n",
			want: Server{
				Config:             remote("s", "https://example.com/mcp", nil),
				IgnoredRunSettings: []string{"http_headers_helper"},
			},
		},
		{
			name: "codex keeps a static header while its env override is unset or blank",
			file: "config.toml",
			config: "[mcp_servers.s]\nurl = \"https://example.com/mcp\"\nhttp_headers = { X-Team = \"default\", X-Org = \"acme\" }\n" +
				"env_http_headers = { X-Team = \"MINI_TEST_UNSET_KEY\", X-Org = \"MINI_TEST_BLANK_KEY\" }\n",
			want: Server{
				Config: remote(
					"s",
					"https://example.com/mcp",
					map[string]string{"X-Team": "default", "X-Org": "acme"},
				),
				UnusedEnvHeaders: map[string]string{"X-Org": "MINI_TEST_BLANK_KEY", "X-Team": "MINI_TEST_UNSET_KEY"},
			},
		},
		{
			name:   "codex variable named like an editor placeholder is a plain reference",
			file:   "config.toml",
			config: "[mcp_servers.s]\nurl = \"https://example.com/mcp\"\nbearer_token_env_var = \"userHome\"\n",
			want: Server{
				Config: remote(
					"s",
					"https://example.com/mcp",
					map[string]string{"Authorization": "Bearer ${userHome}"},
				),
			},
		},
		{
			name: "codex switched off", file: "config.toml",
			config: "[mcp_servers.s]\ncommand = \"run\"\nenabled = false\n",
			want:   Server{Config: stdio("s", "run"), Disabled: true},
		},
		{
			name: "codex settings mini doesn't carry over are dropped, including ones it has never seen",
			file: "config.toml",
			config: "[mcp_servers.s]\ncommand = \"run\"\ntool_timeout_sec = 60\n" +
				"default_tools_approval_mode = \"prompt\"\nsetting_added_later = true\n",
			want: Server{Config: stdio("s", "run")},
		},
		{
			name: "codex cwd is ignored and named", file: "config.toml",
			config: "[mcp_servers.s]\ncommand = \"run\"\ncwd = \"/srv/app\"\n",
			want:   Server{Config: stdio("s", "run"), IgnoredRunSettings: []string{"cwd"}},
		},
	}
	t.Setenv("MINI_TEST_SET_KEY", "synthetic")
	t.Setenv("MINI_TEST_BLANK_KEY", " ")
	runReaderCases(t, ReadCodex, tests)
}

func TestParseCodex_toolLimits_exposeTheToolsCodexExposes(t *testing.T) {
	tools := []string{"read", "write", "delete"}
	tests := []struct {
		name    string
		limits  string
		enabled []string
	}{
		{name: "no limits", limits: "", enabled: tools},
		{name: "enabled_tools only", limits: `enabled_tools = ["read", "write"]`, enabled: []string{"read", "write"}},
		{name: "disabled_tools only", limits: `disabled_tools = ["delete"]`, enabled: []string{"read", "write"}},
		{
			name:    "both: enabled_tools first, then disabled_tools",
			limits:  "enabled_tools = [\"read\", \"delete\"]\ndisabled_tools = [\"delete\", \"write\"]",
			enabled: []string{"read"},
		},
		{name: "an empty enabled_tools", limits: "enabled_tools = []", enabled: nil},
		{name: "an empty disabled_tools", limits: "disabled_tools = []", enabled: tools},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			servers, err := ParseCodex([]byte("[mcp_servers.files]\ncommand = \"files-server\"\n" + tt.limits + "\n"))
			if err != nil {
				t.Fatal(err)
			}
			if got := enabledTools(servers["files"].Config, tools); !reflect.DeepEqual(got, tt.enabled) {
				t.Errorf("enabled through mini = %v, want %v, the tools Codex exposes", got, tt.enabled)
			}
		})
	}
}

func TestParseCodex_toolLimitsSurviveTheServerFile(t *testing.T) {
	servers, err := ParseCodex(
		[]byte("[mcp_servers.files]\ncommand = \"files-server\"\nenabled_tools = [\"read\", \"Read\"]\n"),
	)
	if err != nil {
		t.Fatal(err)
	}
	configDir := t.TempDir()
	if _, err = config.CreateServerFile(configDir, servers["files"].Config); err != nil {
		t.Fatal(err)
	}

	written, err := config.ReadUnexpandedServer(configDir, "files")
	if err != nil {
		t.Fatal(err)
	}

	if got := enabledTools(written, []string{"read", "delete"}); !reflect.DeepEqual(got, []string{"read"}) {
		t.Errorf("enabled after writing files.yaml = %v, want [read]", got)
	}
}

func enabledTools(sc config.ServerConfig, tools []string) []string {
	var enabled []string
	for _, tool := range tools {
		if sc.Permissions.Enables(tool) {
			enabled = append(enabled, tool)
		}
	}
	return enabled
}

func TestReadCodex_aMalformedEntryIsAnError(t *testing.T) {
	if _, err := ReadCodex(
		writeClientConfig(t, "config.toml", "[mcp_servers.s]\nargs = \"not a list\"\n"),
	); err == nil {
		t.Fatal("expected a parse error")
	}
}

func TestKnownCodexConfigFollowsCodexHome(t *testing.T) {
	codexPath := func() string {
		for _, a := range Known("/home/user") {
			if a.Name == "Codex" {
				return a.ConfigPath
			}
		}
		return ""
	}
	t.Setenv("CODEX_HOME", "")
	if got := codexPath(); got != filepath.Join("/home/user", ".codex", "config.toml") {
		t.Errorf("default Codex config = %q, want ~/.codex/config.toml", got)
	}
	t.Setenv("CODEX_HOME", "/srv/codex")
	if got := codexPath(); got != filepath.Join("/srv/codex", "config.toml") {
		t.Errorf("Codex config with CODEX_HOME set = %q, want /srv/codex/config.toml", got)
	}
}
