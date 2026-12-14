package agents

import (
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/getfusi/mini/internal/config"
)

func TestClaudeReader(t *testing.T) {
	tests := []readerCase{
		{
			name:   "claude desktop stdio entry, env as a sorted KEY=VALUE list",
			file:   "claude.json",
			config: `{"mcpServers":{"s":{"command":"npx","args":["server-github"],"env":{"B":"2","A":"1"}}}}`,
			want: Server{
				Config: config.ServerConfig{
					Name:    "s",
					Command: "npx",
					Args:    []string{"server-github"},
					Env:     []string{"A=1", "B=2"},
				},
			},
		},
		{
			name:   "claude http entry by url keeps headers",
			file:   "claude.json",
			config: `{"mcpServers":{"s":{"type":"http","url":"https://example.com/mcp","headers":{"Authorization":"Bearer ${GH}"}}}}`,
			want: Server{
				Config: remote("s", "https://example.com/mcp", map[string]string{"Authorization": "Bearer ${GH}"}),
			},
		},
		{
			name: "claude sse type is http", file: "claude.json",
			config: `{"mcpServers":{"s":{"type":"sse","url":"https://sse.example.com"}}}`,
			want:   Server{Config: remote("s", "https://sse.example.com", nil)},
		},
		{
			name:   "claude ${VAR} in args is kept in the agent",
			file:   "claude.json",
			config: `{"mcpServers":{"s":{"command":"run","args":["--root","${HOME}/src"]}}}`,
			want: Server{
				Config:           stdio("s", "run", "--root", "${HOME}/src"),
				UnexpandableRefs: []string{"an environment variable in command or args"},
			},
		},
		{
			name: "claude $ in args is literal, as Claude Code passes it", file: "claude.json",
			config: `{"mcpServers":{"s":{"command":"grep","args":["^end$"]}}}`,
			want:   Server{Config: stdio("s", "grep", "^end$")},
		},
		{
			name:   "claude default-value syntax is kept in the agent",
			file:   "claude.json",
			config: `{"mcpServers":{"s":{"url":"https://example.com/mcp","headers":{"Authorization":"Bearer ${GH:-none}"}}}}`,
			want: Server{
				Config: remote(
					"s",
					"https://example.com/mcp",
					map[string]string{"Authorization": "Bearer ${GH:-none}"},
				),
				UnexpandableRefs: []string{"an environment variable syntax mini doesn't read"},
			},
		},
		{
			name:   "cursor ${env:VAR} becomes ${VAR}",
			file:   "mcp.json",
			config: `{"mcpServers":{"s":{"url":"https://example.com/mcp","headers":{"Authorization":"Bearer ${env:API_KEY}"}}}}`,
			want: Server{
				Config: remote("s", "https://example.com/mcp", map[string]string{"Authorization": "Bearer ${API_KEY}"}),
			},
		},
		{
			name: "cursor envFile is ignored and named", file: "mcp.json",
			config: `{"mcpServers":{"s":{"command":"run","envFile":".env"}}}`,
			want:   Server{Config: stdio("s", "run"), IgnoredRunSettings: []string{"envFile"}},
		},
		{
			name: "a disabled entry stays disabled", file: "mcp.json",
			config: `{"mcpServers":{"s":{"command":"run","disabled":true,"disabledTools":["delete"]}}}`,
			want:   Server{Config: stdio("s", "run"), Disabled: true},
		},
		{
			name:   "claude oauth client ID and callback port are kept",
			file:   "claude.json",
			config: `{"mcpServers":{"s":{"type":"http","url":"https://example.com/mcp","oauth":{"clientId":"abc123","callbackPort":3118}}}}`,
			want: Server{Config: withAuth(remote("s", "https://example.com/mcp", nil), &config.AuthConfig{
				Type: config.AuthTypeOAuth2, ClientID: "abc123", CallbackPort: 3118,
			})},
		},
		{
			name:   "claude oauth callback port alone is kept for dynamic registration",
			file:   "claude.json",
			config: `{"mcpServers":{"s":{"type":"http","url":"https://example.com/mcp","oauth":{"callbackPort":8080}}}}`,
			want: Server{Config: withAuth(remote("s", "https://example.com/mcp", nil), &config.AuthConfig{
				Type: config.AuthTypeOAuth2, CallbackPort: 8080,
			})},
		},
		{
			name:   "claude oauth keys mini has no counterpart for are named",
			file:   "claude.json",
			config: `{"mcpServers":{"s":{"type":"http","url":"https://example.com/mcp","oauth":{"clientId":"abc123","scopes":"a b"}}}}`,
			want: Server{
				Config: withAuth(remote("s", "https://example.com/mcp", nil), &config.AuthConfig{
					Type: config.AuthTypeOAuth2, ClientID: "abc123",
				}),
				IgnoredRunSettings: []string{"oauth.scopes"},
			},
		},
		{
			name:   "claude entry without oauth is unchanged",
			file:   "claude.json",
			config: `{"mcpServers":{"s":{"type":"http","url":"https://example.com/mcp"}}}`,
			want:   Server{Config: remote("s", "https://example.com/mcp", nil)},
		},
		{
			name:   "cursor editor placeholders are kept in the agent",
			file:   "mcp.json",
			config: `{"mcpServers":{"s":{"command":"run","env":{"ROOT":"${workspaceFolder}/data"}}}}`,
			want: Server{
				Config: config.ServerConfig{
					Name:    "s",
					Command: "run",
					Env:     []string{"ROOT=${workspaceFolder}/data"},
				},
				UnexpandableRefs: []string{"an editor placeholder like ${userHome}"},
			},
		},
	}
	runReaderCases(t, ReadClaude, tests)
}

func TestReadClaude_projectServersAreLeftToTheirProjects(t *testing.T) {
	path := writeClientConfig(t, "claude.json", `{
		"mcpServers":{"user":{"command":"run"}},
		"projects":{"/home/user/proj":{"mcpServers":{"project":{"command":"run"}}}}
	}`)
	got, err := ReadClaude(path)
	if err != nil || !reflect.DeepEqual(slices.Sorted(maps.Keys(got)), []string{"user"}) {
		t.Fatalf("ReadClaude = %v, %v; want only the user-scoped server", got, err)
	}
	onlyProjects := writeClientConfig(
		t,
		"claude.json",
		`{"projects":{"/home/user/proj":{"mcpServers":{"project":{"command":"run"}}}}}`,
	)
	if got, err := ReadClaude(onlyProjects); err != nil || len(got) != 0 {
		t.Fatalf("ReadClaude with only project servers = %v, %v; want nothing", got, err)
	}
}

func TestReadClaude_aNonObjectOAuthOnlyAffectsItsEntry(t *testing.T) {
	path := writeClientConfig(t, "claude.json", `{"mcpServers":{
		"bad":{"type":"http","url":"https://bad.example.com/mcp","oauth":true},
		"good":{"type":"http","url":"https://good.example.com/mcp","oauth":{"clientId":"abc123"}}
	}}`)
	got, err := ReadClaude(path)
	if err != nil {
		t.Fatalf("ReadClaude: %v", err)
	}
	bad, good := got["bad"], got["good"]
	if bad.Config.Auth != nil || !slices.Equal(bad.IgnoredRunSettings, []string{"oauth"}) {
		t.Errorf("bad entry = %#v; want no auth and oauth named as ignored", bad)
	}
	wantGood := withAuth(remote("good", "https://good.example.com/mcp", nil), &config.AuthConfig{
		Type: config.AuthTypeOAuth2, ClientID: "abc123",
	})
	if !reflect.DeepEqual(good, Server{Config: wantGood}) {
		t.Errorf("good entry = %#v; want %#v", good, Server{Config: wantGood})
	}
}

func TestReadClaude_aMistypedClientIDIsNamedAsIgnored(t *testing.T) {
	path := writeClientConfig(t, "claude.json", `{"mcpServers":{
		"acme":{"type":"http","url":"https://acme.example.com/mcp","oauth":{"clientId":123,"callbackPort":3118}}
	}}`)
	got, err := ReadClaude(path)
	if err != nil {
		t.Fatalf("ReadClaude: %v", err)
	}
	if ignored := got["acme"].IgnoredRunSettings; !slices.Equal(ignored, []string{"oauth.clientId"}) {
		t.Errorf("ignored settings = %v, want the unreadable client ID named", ignored)
	}
}

func TestReadClaude_missingFileIsAnError(t *testing.T) {
	if _, err := ReadClaude(filepath.Join(tempDir(t), "missing.json")); err == nil {
		t.Fatal("expected an error for a missing file")
	}
}

func TestReadClaude_aMalformedEntryIsAnError(t *testing.T) {
	if _, err := ReadClaude(
		writeClientConfig(t, "claude.json", `{"mcpServers":{"s":{"args":"not a list"}}}`),
	); err == nil {
		t.Fatal("expected a parse error")
	}
}

func withAuth(sc config.ServerConfig, auth *config.AuthConfig) config.ServerConfig {
	sc.Auth = auth
	return sc
}
