package configui

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/getfusi/mini/internal/config"
)

type Backend interface {
	Server(name string) (ServerView, error)
	// ApplyPermissions returns once agents see the change.
	ApplyPermissions(name string, req ApplyRequest) (ServerView, error)
	Call(ctx context.Context, req CallRequest) (CallResult, error)
}

var (
	ErrUnknownServer    = errors.New("unknown server")
	ErrCannotSave       = errors.New("couldn't save")
	ErrFileHasMistake   = errors.New("the server's settings file has a mistake")
	ErrNotConnected     = errors.New("the server's tools aren't known until it connects")
	ErrChangedSinceLoad = errors.New("the tool settings changed since this page loaded")
)

type State string

const (
	StateLoggingIn  State = "logging_in"
	StateConnecting State = "connecting"
	StateReady      State = "ready"
	StateNeedsLogin State = "needs_login"
	StateNeedsToken State = "needs_token"
	StateFailed     State = "failed"
	StateDisabled   State = "disabled"
)

// ServerView carries codes, not prose: the page writes its own text for each, naming ConfigFile
// where the fix is an edit.
type ServerView struct {
	Name       string   `json:"name"`
	State      State    `json:"state"`
	Host       string   `json:"host,omitempty"`
	ConfigFile string   `json:"config_file,omitempty"`
	Retrying   bool     `json:"retrying,omitempty"`
	MissingEnv []string `json:"missing_env,omitempty"`
	// UnsetEnvRemedy is config.UnsetEnvRemedy for MissingEnv, so the page words it as the terminal does.
	UnsetEnvRemedy string `json:"unset_env_remedy,omitempty"`
	// ShellProfileError is mini's own text, never the shell's output, which can hold values.
	ShellProfileError string                   `json:"shell_profile_error,omitempty"`
	Untrusted         bool                     `json:"untrusted,omitempty"`
	Unreadable        bool                     `json:"unreadable,omitempty"`
	ConfigProblem     *ConfigProblem           `json:"config_problem,omitempty"`
	Permissions       config.PermissionsConfig `json:"permissions"`
	// LastError is the last failed connect's own text, the one place an upstream's words reach the
	// page: mini has no code for every way a connect can fail.
	LastError string `json:"last_error,omitempty"`
	// Command and CommandProblem say a stdio server's command couldn't be run; mini keeps retrying,
	// so installing it or fixing the file brings the server up.
	Command        string         `json:"command,omitempty"`
	CommandProblem CommandProblem `json:"command_problem,omitempty"`
	// LoginRevoked marks a ready server whose refresh token was rejected: it stays connected and lists
	// its tools, but agents' calls fail until a new login.
	LoginRevoked bool   `json:"login_revoked,omitempty"`
	Tools        []Tool `json:"tools"`
	ToolCount    int    `json:"tool_count,omitempty"`
}

// ConfigProblem is a mistake that keeps the server's file, or only its trimming rules, from being used.
type ConfigProblem struct {
	OnlyTrimmingRules bool   `json:"only_trimming_rules,omitempty"`
	Rule              string `json:"rule,omitempty"`
	Detail            string `json:"detail"`
	UsesPrevious      bool   `json:"uses_previous,omitempty"`
}

type ApplyRequest struct {
	NewTools config.Permission            `json:"new_tools,omitempty"`
	Tools    map[string]config.Permission `json:"tools"`
	Remove   []string                     `json:"remove"`
	// The save is refused with ErrChangedSinceLoad when the file no longer matches Loaded.
	Loaded *config.PermissionsConfig `json:"loaded"`
}

type CommandProblem string

const (
	CommandMissing       CommandProblem = "missing"
	CommandNotOnPath     CommandProblem = "not_on_path"
	CommandNotExecutable CommandProblem = "not_executable"
)

type Tool struct {
	Name         string            `json:"name"`
	Title        string            `json:"title,omitempty"`
	Description  string            `json:"description,omitempty"`
	Annotations  json.RawMessage   `json:"annotations,omitempty"`
	InputSchema  json.RawMessage   `json:"inputSchema,omitempty"`
	OutputSchema json.RawMessage   `json:"outputSchema,omitempty"`
	Permission   config.Permission `json:"permission"`
}
