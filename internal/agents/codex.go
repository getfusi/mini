package agents

import (
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/getfusi/mini/internal/config"
)

type codexMCPEntry struct {
	clientEntryFields
	URL               string            `toml:"url"`
	EnvHTTPHeaders    map[string]string `toml:"env_http_headers"`
	BearerTokenEnvVar string            `toml:"bearer_token_env_var"`
	Enabled           *bool             `toml:"enabled"`
	// Set but empty, enabled_tools lets no tool through, so unset and empty differ.
	EnabledTools  *[]string `toml:"enabled_tools"`
	DisabledTools []string  `toml:"disabled_tools"`
}

var codexFormat = entryFormat{
	ignoredRunSettings: []string{
		"cwd",
		"environment_id",
		"http_headers_helper",
		"auth",
		"oauth",
		"oauth_resource",
		"scopes",
	},
}

// ReadCodex reads a Codex config.toml: [mcp_servers.NAME] tables with command/args/env or url.
func ReadCodex(path string) (map[string]Server, error) {
	return readParsed(path, ParseCodex)
}

func ParseCodex(data []byte) (map[string]Server, error) {
	entries, keys, err := decodeCodexEntries(data)
	if err != nil {
		return nil, err
	}
	return importedServers(entries, keys, codexFormat), nil
}

func decodeCodexEntries(data []byte) (map[string]codexMCPEntry, map[string][]string, error) {
	var cfg struct {
		McpServers map[string]toml.Primitive `toml:"mcp_servers"`
	}
	md, err := toml.Decode(string(data), &cfg)
	if err != nil {
		return nil, nil, err
	}
	entries := make(map[string]codexMCPEntry, len(cfg.McpServers))
	keys := make(map[string][]string, len(cfg.McpServers))
	for name, primitive := range cfg.McpServers {
		var fields map[string]any
		var entry codexMCPEntry
		if err := md.PrimitiveDecode(primitive, &fields); err != nil {
			return nil, nil, fmt.Errorf("server %q: %w", name, err)
		}
		if err := md.PrimitiveDecode(primitive, &entry); err != nil {
			return nil, nil, fmt.Errorf("server %q: %w", name, err)
		}
		entries[name], keys[name] = entry, slices.Collect(maps.Keys(fields))
	}
	return entries, keys, nil
}

func (e codexMCPEntry) server(name string) Server {
	s := e.connection(name)
	s.Disabled = switchedOff(e.Enabled)
	s.Config.Permissions = codexToolLimits(e.EnabledTools, e.DisabledTools)
	return s
}

func (e codexMCPEntry) connection(name string) Server {
	if e.URL == "" {
		return Server{Config: e.stdioServer(name)}
	}
	fields := e.clientEntryFields
	var unusedOverrides map[string]string
	fields.Headers, unusedOverrides = e.headers()
	return Server{Config: fields.httpServer(name, e.URL), UnusedEnvHeaders: unusedOverrides}
}

// codexToolLimits gives the tools Codex exposes as mini's visibility: Codex keeps only enabled_tools
// when it is set, then removes disabled_tools.
func codexToolLimits(enabled *[]string, disabled []string) *config.PermissionsConfig {
	if enabled == nil {
		if len(disabled) == 0 {
			return nil
		}
		return &config.PermissionsConfig{Hidden: slices.Clone(disabled)}
	}
	hidden := config.PermissionsConfig{Hidden: disabled}
	var visible []string
	for _, tool := range *enabled {
		if !hidden.Hides(tool) {
			visible = append(visible, tool)
		}
	}
	return &config.PermissionsConfig{NewTools: config.NewToolsHidden, Visible: visible}
}

func (e codexMCPEntry) headers() (map[string]string, map[string]string) {
	headers := maps.Clone(e.Headers)
	var unusedOverrides map[string]string
	for _, name := range slices.Sorted(maps.Keys(e.EnvHTTPHeaders)) {
		envVar := e.EnvHTTPHeaders[name]
		// Codex keeps the static header while the variable is unset; mini can't make a reference
		// optional, so the choice is made once, at import.
		switch {
		case strings.TrimSpace(os.Getenv(envVar)) != "" || !hasHeaderAnyCase(headers, name):
			headers = replaceHeaderAnyCase(headers, name, "${"+envVar+"}")
		case unusedOverrides == nil:
			unusedOverrides = map[string]string{name: envVar}
		default:
			unusedOverrides[name] = envVar
		}
	}
	if e.BearerTokenEnvVar != "" {
		headers = replaceHeaderAnyCase(headers, "Authorization", "Bearer ${"+e.BearerTokenEnvVar+"}")
	}
	return headers, unusedOverrides
}

func hasHeaderAnyCase(headers map[string]string, name string) bool {
	return slices.ContainsFunc(slices.Collect(maps.Keys(headers)), func(existing string) bool {
		return strings.EqualFold(existing, name)
	})
}

func replaceHeaderAnyCase(headers map[string]string, name, value string) map[string]string {
	if headers == nil {
		headers = map[string]string{}
	}
	for existing := range headers {
		if strings.EqualFold(existing, name) {
			delete(headers, existing)
		}
	}
	headers[name] = value
	return headers
}
