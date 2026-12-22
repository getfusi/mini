package config

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/getfusi/mini/internal/defaults"
)

// ValidServerName is enforced at every input boundary: its character set keeps names safe in file
// paths, and it refuses "__" and a trailing "_" because agents see server__tool and calls split at
// the first "__", so "notes_" would offer the same tool names as "notes" and lose every call.
var ValidServerName = regexp.MustCompile(`^_?[a-zA-Z0-9-]+(_[a-zA-Z0-9-]+)*$`)

// ValidToolName matches tool names: alphanumeric, underscores, hyphens, dots.
// Dots allow namespaced tools (e.g. "issues.list"). Slashes are excluded to
// prevent future path traversal risk if tool names are ever used in file paths.
var ValidToolName = regexp.MustCompile(`^[a-zA-Z0-9_.-]+$`)

// Only ${VAR} form (not bare $VAR) avoids false positives in shell args and YAML comments.
var envVarRef = regexp.MustCompile(`\$\{([^}]+)\}`)

// LoadMain loads global settings and returns config.yaml parse and interpolation errors.
func LoadMain(configDir string) (*Config, error) {
	return loadMainConfig(configDir)
}

// LoadMainOrDefaults is for running mini rather than editing its settings: a config.yaml that
// fails to load gives the default settings and the problem, so one typo can't take every server
// away from every agent.
func LoadMainOrDefaults(configDir string) (*Config, error) {
	cfg, err := loadMainConfig(configDir)
	if err != nil {
		return DefaultConfig(), err
	}
	return cfg, nil
}

func loadMainConfig(dir string) (*Config, error) {
	cfg := DefaultConfig()
	data, err := readMainConfigFile(dir)
	if err != nil {
		return nil, err
	}
	if data == nil {
		return cfg, nil
	}
	path := MainConfigPath(dir)
	if parseErr := yaml.Unmarshal(data, cfg); parseErr != nil {
		return nil, fmt.Errorf("parse config %s: %w", path, parseErr)
	}
	if unknownErr := refuseUnknownSettings(data, &Config{}); unknownErr != nil {
		return nil, fmt.Errorf("%s: %w", path, unknownErr)
	}
	responseDir, err := expandEnvValue("response_dir", cfg.ResponseDir, os.LookupEnv)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	cfg.ResponseDir = responseDir
	if err := ValidResponseFormat(cfg.ResponseFormat); err != nil {
		return nil, fmt.Errorf("%s: response_format: %w", path, err)
	}
	if cfg.DocTextLimit < 0 {
		return nil, fmt.Errorf("%s: doc_text_limit: must be 0 or more, 0 turns it off", path)
	}
	return cfg, nil
}

func MainConfigPath(configDir string) string {
	return filepath.Join(configDir, "config.yaml")
}

func readMainConfigFile(dir string) ([]byte, error) {
	path := MainConfigPath(dir)
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}
	return data, nil
}

// HasBundledAuth reports whether loading sc merges in a vendor's bundled auth config,
// which an explicit auth block in its file would shadow.
func (sc ServerConfig) HasBundledAuth() bool {
	return bundledAuth(sc) != nil
}

func bundledAuth(sc ServerConfig) *AuthConfig {
	key := defaults.MatchKnownServer(sc.Command, sc.Args, sc.URL)
	if key == "" {
		return nil
	}
	data := defaults.AuthFor(key)
	if data == nil {
		return nil
	}
	var ac AuthConfig
	if yaml.Unmarshal(data, &ac) != nil {
		return nil
	}
	return &ac
}

func DefaultConfigDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve user home directory: %w", err)
	}
	return filepath.Join(home, ".mini"), nil
}

var unknownFieldLine = regexp.MustCompile(`^line (\d+): field `)

// refuseUnknownSettings expects data that already decodes into known, so what strict decoding adds is unknown settings.
func refuseUnknownSettings(data []byte, known any) error {
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	var failure *yaml.TypeError
	if !errors.As(decoder.Decode(known), &failure) {
		return nil
	}
	var lines []string
	for _, text := range failure.Errors {
		if found := unknownFieldLine.FindStringSubmatch(text); found != nil {
			lines = append(lines, found[1])
		}
	}
	// Give the line, not the key, because YAML reads a token as a key in {token:abc}.
	return fmt.Errorf("unknown setting on %s; fix the spelling or delete it", listLines(lines))
}

func listLines(lines []string) string {
	slices.SortFunc(lines, func(a, b string) int { return cmp.Or(len(a)-len(b), strings.Compare(a, b)) })
	lines = slices.Compact(lines)
	last := len(lines) - 1
	if last < 1 {
		return "line " + strings.Join(lines, "")
	}
	return "lines " + strings.Join(lines[:last], ", ") + " and " + lines[last]
}
