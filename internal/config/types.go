package config

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

// TimeoutSpec is the decoded form of the three-way timeout convention.
type TimeoutSpec struct {
	Duration time.Duration
	Enabled  bool
}

// Leaves out the value, which can be a token typed on the wrong line.
var errBadTimeout = errors.New("use a number and a unit, like 30s or 5m, or 0 for no limit")

// ParseTimeoutSpec decodes the three-way timeout convention: "" returns def enabled,
// "0" disables, any other value is parsed as a positive duration.
// Duration is only meaningful when Enabled is true.
func ParseTimeoutSpec(spec string, def time.Duration) (TimeoutSpec, error) {
	switch spec {
	case "":
		return TimeoutSpec{Duration: def, Enabled: true}, nil
	case "0":
		return TimeoutSpec{}, nil
	}
	d, err := time.ParseDuration(spec)
	if err != nil {
		return TimeoutSpec{}, errBadTimeout
	}
	if d <= 0 {
		return TimeoutSpec{}, errBadTimeout
	}
	return TimeoutSpec{Duration: d, Enabled: true}, nil
}

// 55s because AI tools give up at about 60s: stopping first means the user sees mini's clear error, not theirs.
const DefaultToolTimeout = 55 * time.Second

// ToolCallLimit is how long one call to this server may take; bounded is false for tool_timeout: 0.
func (sc ServerConfig) ToolCallLimit() (limit time.Duration, bounded bool) {
	ts, err := ParseTimeoutSpec(sc.ToolTimeout, DefaultToolTimeout)
	if err != nil {
		return DefaultToolTimeout, true // only a config built in code gets here, because loading rejects an invalid tool_timeout
	}
	return ts.Duration, ts.Enabled
}

type ResponseFormat string

const (
	FormatJSON ResponseFormat = "json"
	FormatToon ResponseFormat = "toon"
)

// EffectiveFormat returns the first non-empty of explicit, projection, and
// global, in that priority order, defaulting to FormatJSON.
func EffectiveFormat(explicit, projection, global ResponseFormat) ResponseFormat {
	switch {
	case explicit != "":
		return explicit
	case projection != "":
		return projection
	case global != "":
		return global
	default:
		return FormatJSON
	}
}

// ProjectionFormat returns p.Format, or "" if p is nil.
func ProjectionFormat(p *ProjectionConfig) ResponseFormat {
	if p == nil {
		return ""
	}
	return p.Format
}

// AnyTool is the projections key for the rule of every tool without its own.
const AnyTool = "*"

// ProjectionForTool returns the tool's own rule in rules, else its AnyTool rule, or nil if neither is set.
func ProjectionForTool(rules map[string]*ProjectionConfig, tool string) *ProjectionConfig {
	if p := rules[tool]; p != nil {
		return p
	}
	return rules[AnyTool]
}

// ValidResponseFormat reports whether format is a recognized response_format
// or projection format value.
func ValidResponseFormat(format ResponseFormat) error {
	switch format {
	case "", FormatJSON, FormatToon:
		return nil
	case "mini":
		return fmt.Errorf(`response format "mini" was renamed to "toon"; use "toon" instead`)
	default:
		return fmt.Errorf("invalid response format %q: must be \"json\" or \"toon\"", format)
	}
}

// Config is the top-level mini configuration.
type Config struct {
	// DefaultTextLimit is the default max chars for string fields across all
	// projections. 0 means no limit. Override per-field with text_limits in a
	// projection config.
	DefaultTextLimit int `yaml:"default_text_limit"`

	// DocTextLimit replaces default_text_limit for a result's one long text, so a fetched page or file
	// isn't cut at default_text_limit. 0, or a value at or below default_text_limit, turns it off.
	DocTextLimit int `yaml:"doc_text_limit"`

	// ContentFields are field names that get HTML/MD stripped automatically
	// when their value is >= AutoStripThreshold chars.
	// Defaults to common content fields: body, description, summary, etc.
	ContentFields []string `yaml:"content_fields,omitempty"`

	// AutoStripThreshold is the min char length for auto-stripping content fields.
	// 0 means disabled (default). Enable only if your upstreams embed raw HTML
	// in responses — modern markdown is better left intact for LLMs.
	AutoStripThreshold int `yaml:"auto_strip_threshold"`

	// ResponseDir overrides where response files are written.
	// Defaults to ~/.mini/internal/responses/
	ResponseDir string `yaml:"response_dir"`

	// ResponseTTL is how long response files live (e.g. "1h"). Default: 24h.
	ResponseTTL string `yaml:"response_ttl"`

	// ResponseDiskBudgetMB is the max disk usage for response files. Default: 500.
	// Oldest files are evicted when the budget is exceeded.
	ResponseDiskBudgetMB int `yaml:"response_disk_budget_mb"`

	// ResponseFormat controls how tool results are rendered to agents.
	// "json" (default) returns the full envelope. "toon" encodes the same
	// envelope as TOON — useful for agents that handle plain text better.
	ResponseFormat ResponseFormat `yaml:"response_format"`

	// LogLevel: debug, info, warn, error. Default: info.
	LogLevel string `yaml:"log_level"`

	// DangerousAllowRuntimeStdio permits add_server to launch arbitrary stdio
	// subprocesses at runtime. Off by default — stdio transports exec commands
	// and should only be registered at startup from trusted config files.
	DangerousAllowRuntimeStdio bool `yaml:"dangerous_allow_runtime_stdio"`

	// DangerousAllowPrivateURLs disables SSRF protection on add_server, allowing
	// upstream URLs that resolve to private/loopback addresses. Only useful in
	// test environments where upstreams run on localhost.
	DangerousAllowPrivateURLs bool `yaml:"dangerous_allow_private_urls"`

	// BrowserCommand sets the browser mini opens for a login.
	BrowserCommand string `yaml:"browser_command,omitempty"`

	// DisableLoginBrowserOpen stops mini opening a browser for any login. The login URL is still
	// printed or returned.
	DisableLoginBrowserOpen bool `yaml:"disable_login_browser_open,omitempty"`
}

type SessionMode string

const (
	SessionModeShared     SessionMode = "shared"
	SessionModePerSession SessionMode = "per_session"
)

// Under what Claude Code and Codex keep of one result (docs/internal/large-mcp-responses.md).
const DefaultDocTextLimit = 25_000

var DefaultContentFields = []string{
	"body", "description", "text", "readme", "content", "message", "summary", "patch",
}

func DefaultConfig() *Config {
	return &Config{
		DefaultTextLimit:     2000,
		DocTextLimit:         DefaultDocTextLimit,
		AutoStripThreshold:   0,
		ResponseTTL:          "24h",
		ResponseDiskBudgetMB: 500,
		LogLevel:             "info",
		ContentFields:        DefaultContentFields,
	}
}

type TransportKind string

const (
	TransportStdio      TransportKind = "stdio"
	TransportHTTP       TransportKind = "http"
	TransportSSE        TransportKind = "sse"
	TransportStreamable TransportKind = "streamable"
)

// ServerConfig describes one upstream MCP server.
type ServerConfig struct {
	// Name is never read from a server file: on disk, the file name servers/<name>.yaml names the server.
	Name string `yaml:"-"`

	// Command and Args for stdio transport.
	Command string   `yaml:"command,omitempty"`
	Args    []string `yaml:"args,omitempty"`

	// Env vars to set for the subprocess.
	Env []string `yaml:"env,omitempty"`

	// Transport type: "stdio", "http", "sse", "streamable". Left out, it is http for a URL and stdio for a command.
	Transport TransportKind `yaml:"transport,omitempty"`

	// URL for SSE/streamable transport.
	URL string `yaml:"url,omitempty"`

	// Headers for HTTP transport. Values support ${ENV_VAR} expansion.
	Headers map[string]string `yaml:"headers,omitempty"`

	// Auth configuration.
	Auth *AuthConfig `yaml:"auth,omitempty"`

	// Permissions config.
	Permissions *PermissionsConfig `yaml:"permissions,omitempty"`

	// Projections maps tool name → projection config.
	Projections map[string]*ProjectionConfig `yaml:"-"`

	// ToolTimeout is the per-call deadline (e.g. "30s", "5m"). Default DefaultToolTimeout, "0" = no timeout.
	// Supports long durations for slow tools (e.g. "10m" for AI-powered analysis).
	ToolTimeout string `yaml:"tool_timeout,omitempty"`

	// HTTPClientTimeout caps each HTTP request to this server, reading its whole reply included. Unset or "0" = no cap.
	HTTPClientTimeout string `yaml:"http_client_timeout,omitempty"`

	// HandshakeTimeout is the deadline for each handshake with this upstream, at startup, on
	// reconnect and for per-session dials: subprocess spawn (stdio) or initialize (HTTP) through
	// the first tools/list.
	// Default "30s", or "1m" when mini connects a command server in the background. "0" = no deadline.
	HandshakeTimeout string `yaml:"handshake_timeout,omitempty"`

	// DisableRetryOnRateLimit disables mini's automatic retry after a 429, and after a 503 to tool
	// discovery, for this server. A tool call that gets a 503 is never retried.
	// When true, these errors are returned immediately to the agent.
	// Default false: mini retries with Retry-After back-off, hiding transient limits.
	DisableRetryOnRateLimit bool `yaml:"disable_retry_on_rate_limit,omitempty"`

	// SessionMode controls upstream connection sharing:
	//   unset         — a URL server has one connection; a command server runs once per folder that chats start in
	//   "shared"      — one connection for every chat, whatever its folder
	//   "per_session" — one connection per chat
	SessionMode SessionMode `yaml:"session_mode,omitempty"`

	// Enabled defaults to true.
	Enabled *bool `yaml:"enabled,omitempty"`

	// AgentAdded marks a server the config tool saved for an agent; deleting the line trusts it.
	// OAuth detection skips it: its own metadata would choose where the user's code is sent.
	AgentAdded bool `yaml:"agent_added,omitempty" json:"-"`
	// UnsetEnv leaves the fields as written, so connecting or logging in must refuse the server.
	UnsetEnv       error        `yaml:"-" json:"-"`
	ProjectionsErr *SourceError `yaml:"-" json:"-"`
}

func (sc ServerConfig) IsEnabled() bool {
	return sc.Enabled == nil || *sc.Enabled
}

func (sc ServerConfig) IsHTTPTransport() bool {
	switch sc.Transport {
	case TransportHTTP, TransportSSE, TransportStreamable:
		return true
	case TransportStdio:
		return false
	}
	return false
}

type AuthKind string

const (
	AuthTypeAPIKey AuthKind = "apikey"
	AuthTypeBearer AuthKind = "bearer"
	AuthTypeOAuth2 AuthKind = "oauth2"
)

// AuthConfig describes how to authenticate with an upstream server.
type AuthConfig struct {
	// Type: AuthTypeAPIKey, AuthTypeBearer, or AuthTypeOAuth2
	Type AuthKind `yaml:"type"`

	// For apikey/bearer: the token value or env var reference (${MY_TOKEN})
	Token string `yaml:"token,omitempty"`

	// Header name for injection. Default: "Authorization"
	Header string `yaml:"header,omitempty"`

	// OAuth2 fields
	Issuer       string   `yaml:"issuer,omitempty"`
	ClientID     string   `yaml:"client_id,omitempty"`
	ClientSecret string   `yaml:"client_secret,omitempty"`
	AuthURL      string   `yaml:"auth_url,omitempty"`
	TokenURL     string   `yaml:"token_url,omitempty"`
	Scopes       []string `yaml:"scopes,omitempty"`

	// RFC 7591 field from dynamic client registration; controls how ClientSecret
	// is sent to the token endpoint ("client_secret_basic", "client_secret_post", or "none").
	TokenEndpointAuthMethod string `yaml:"token_endpoint_auth_method,omitempty"`

	// ResourceURL is the token audience sent as the RFC 8707 resource parameter.
	ResourceURL string `yaml:"-"`

	// CallbackPort overrides the loopback port for the OAuth2 redirect URI.
	// Required when using a pre-registered client_id with fixed redirect URIs
	// (e.g. Slack's public MCP client is registered for http://localhost:3118/callback).
	CallbackPort int `yaml:"callback_port,omitempty"`

	// ExtraAuthParams adds fixed key=value parameters to the authorization URL.
	// Use for provider-specific extensions not covered by standard OAuth2 fields.
	ExtraAuthParams map[string]string `yaml:"extra_auth_params,omitempty"`

	// BrowserCmd overrides the command used to open the OAuth2 browser window.
	// Useful for targeting a specific browser profile, e.g.:
	//   open -na "Google Chrome" --args --profile-directory="Profile 1"
	// The auth URL is appended as the final argument.
	// If unset, the platform default opener is used (open/xdg-open/start).
	BrowserCmd string `yaml:"browser_cmd,omitempty"`
}

func (a *AuthConfig) HeaderName() string {
	if a.Header == "" {
		return "Authorization"
	}
	return a.Header
}

func (a *AuthConfig) Clone() *AuthConfig {
	if a == nil {
		return nil
	}
	cp := *a
	cp.Scopes = slices.Clone(a.Scopes)
	cp.ExtraAuthParams = maps.Clone(a.ExtraAuthParams)
	return &cp
}

type PermissionsConfig struct {
	// NewTools also covers every tool without a line in Tools.
	NewTools Permission            `yaml:"new_tools,omitempty" json:"new_tools"`
	Tools    map[string]Permission `yaml:"tools,omitempty"     json:"tools"`
}

type Permission string

const (
	PermissionEnabled  Permission = "enabled"
	PermissionDisabled Permission = "disabled"
)

var KnownPermissions = []Permission{PermissionEnabled, PermissionDisabled}

func (p Permission) Valid() bool { return slices.Contains(KnownPermissions, p) }

func PermissionChoices() string {
	names := make([]string, len(KnownPermissions))
	for i, p := range KnownPermissions {
		names[i] = string(p)
	}
	return strings.Join(names, " or ")
}

// ProjectionConfig defines how to trim tool responses.
type ProjectionConfig struct {
	// Alias replaces the upstream tool name for agents; mini translates back when calling upstream.
	Alias       string         `yaml:"alias,omitempty"          json:"alias,omitempty"`
	IncludeOnly []string       `yaml:"include_only,omitempty"   json:"include_only,omitempty"`
	Exclude     []string       `yaml:"exclude,omitempty"        json:"exclude,omitempty"`
	ListLimits  map[string]int `yaml:"list_limits,omitempty"  json:"list_limits,omitempty"`
	// TextLimits overrides the global DefaultTextLimit per field name.
	// 0 disables truncation for that field (ignoring the global default).
	TextLimits  map[string]int `yaml:"text_limits,omitempty" json:"text_limits,omitempty"`
	StripMarkup bool           `yaml:"strip_markup,omitempty"   json:"strip_markup,omitempty"`
	Format      ResponseFormat `yaml:"format,omitempty"         json:"format,omitempty"`
}
