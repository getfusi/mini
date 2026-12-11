package agents

import (
	"encoding/json"
	"maps"
	"slices"

	"github.com/getfusi/mini/internal/config"
)

type claudeMCPEntry struct {
	clientEntryFields
	Type     string `json:"type"`
	URL      string `json:"url"`
	Disabled bool   `json:"disabled"`
	// Kept raw so a key mini has no counterpart for (scopes, authServerMetadataUrl) is named, not lost silently.
	OAuth map[string]json.RawMessage `json:"oauth"`
}

var claudeFormat = entryFormat{
	ignoredRunSettings: []string{"envFile", "headersHelper"},
	editorPlaceholders: true,
}

// ReadClaude reads Claude Desktop and Claude Code configs, and Cursor's, which share their format.
func ReadClaude(path string) (map[string]Server, error) {
	return readParsed(path, ParseClaude)
}

func ParseClaude(data []byte) (map[string]Server, error) {
	raw, err := claudeUserMCPServers(data)
	if err != nil {
		return nil, err
	}
	entries, keys, err := decodeJSONEntries[claudeMCPEntry](raw)
	if err != nil {
		return nil, err
	}
	servers := importedServers(entries, keys, claudeFormat)
	for name, entry := range entries {
		server := servers[name]
		server.IgnoredRunSettings = append(server.IgnoredRunSettings, entry.unmappedOAuthKeys(server.Config)...)
		servers[name] = server
	}
	return servers, nil
}

func claudeUserMCPServers(data []byte) (map[string]json.RawMessage, error) {
	var doc struct {
		McpServers map[string]json.RawMessage `json:"mcpServers"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	return doc.McpServers, nil
}

func (e claudeMCPEntry) server(name string) Server {
	fields := e.clientEntryFields
	fields.Env, fields.Headers = translateRefs(fields.Env, claudeFormat), translateRefs(fields.Headers, claudeFormat)
	url := e.URL
	if url != "" || e.Type == "http" || e.Type == "sse" {
		sc := fields.httpServer(name, url)
		sc.Auth = e.oauthConfig()
		return Server{Config: sc, Disabled: e.Disabled}
	}
	return Server{Config: fields.stdioServer(name), Disabled: e.Disabled}
}

// Claude keeps the client secret in its keychain, so only the ID and port can come across. The login
// still needs auth.issuer, which a Claude entry doesn't hold.
func (e claudeMCPEntry) oauthConfig() *config.AuthConfig {
	id, port := oauthField[string](e.OAuth, "clientId"), oauthField[int](e.OAuth, "callbackPort")
	if id == "" && port == 0 {
		return nil
	}
	return &config.AuthConfig{Type: config.AuthTypeOAuth2, ClientID: id, CallbackPort: port}
}

// A value of the wrong type reads as absent, so one odd entry never blocks the rest of an import.
func oauthField[T any](oauth map[string]json.RawMessage, key string) T {
	var value T
	_ = json.Unmarshal(oauth[key], &value) //nolint:errcheck // absent or mistyped: the zero value stands
	return value
}

func (e claudeMCPEntry) unmappedOAuthKeys(sc config.ServerConfig) []string {
	var unmapped []string
	for _, key := range slices.Sorted(maps.Keys(e.OAuth)) {
		carried := sc.Auth != nil && (key == "clientId" || key == "callbackPort")
		if !carried {
			unmapped = append(unmapped, "oauth."+key)
		}
	}
	return unmapped
}
