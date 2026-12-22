package config

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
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
		return nil, fmt.Errorf("%s: %w", path, plainYAMLError(parseErr, data))
	}
	if unknownErr := refuseUnusedSettings(data, &Config{}); unknownErr != nil {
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

func refuseUnusedSettings(data []byte, known any) error {
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	var failure *yaml.TypeError
	// data already decodes into known, so strict decoding can only add unknown settings.
	if !errors.As(decoder.Decode(known), &failure) {
		return refuseMoreDocuments(decoder)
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

// refuseMoreDocuments takes a decoder that has read the settings. Decoding stops at the end of a YAML document, which a
// line indented less than the first setting also ends, so mini would run without the permissions below that line.
func refuseMoreDocuments(decoder *yaml.Decoder) error {
	for {
		var ignored any
		err := decoder.Decode(&ignored)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil || ignored != nil {
			return errors.New("mini reads only the first part of this file; " +
				"start every top-level setting at the beginning of its line, and remove any --- or ... line")
		}
	}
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

const (
	eachSettingAdvice = "write each setting on its own line, like name: value, " +
		"and indent the ones inside a group such as headers"
	listAdvice  = "write each item on its own line after a dash, like - NAME=value"
	colonAdvice = "check for a missing space after a colon, two settings on one line, extra indentation, " +
		"or a value that needs quotes because it contains a colon"
	backslashAdvice = `use single quotes, not double, around a value that contains a \`
	lineUpAdvice    = "line up its settings, and check its quotes and dashes"
	quotesAdvice    = "check for a missing or extra quote, comma, ] or }"
	symbolAdvice    = "check its spaces, and put quotes around a value that starts with a symbol"
)

// plainYAMLError never repeats the parser's text, because it can quote a token. Other errors stay as they are.
func plainYAMLError(err error, data []byte) error {
	var misfits *yaml.TypeError
	if errors.As(err, &misfits) {
		return errors.New(misfitMessage(misfits.Errors[0]))
	}
	if text, ok := strings.CutPrefix(err.Error(), "yaml: "); ok {
		return errors.New(syntaxMessage(text, data))
	}
	return err
}

var (
	repeatedSetting = regexp.MustCompile(`^line (\d+): mapping key .* already defined at line (\d+)$`)
	wrongValue      = regexp.MustCompile(`(?s)^line (\d+): cannot unmarshal (\S*).* into (.+)$`)
	syntaxErrorLine = regexp.MustCompile(`^line (\d+): `)
)

func misfitMessage(text string) string {
	if found := repeatedSetting.FindStringSubmatch(text); found != nil {
		return fmt.Sprintf("line %s repeats a setting from line %s; delete one", found[1], found[2])
	}
	found := wrongValue.FindStringSubmatch(text)
	if found == nil {
		return "mistake in the file; " + eachSettingAdvice
	}
	line, got, want := found[1], found[2], found[3]
	switch {
	case strings.HasPrefix(want, "[]"):
		return fmt.Sprintf("line %s must be a list; %s", line, listAdvice)
	case want == "bool":
		return fmt.Sprintf("line %s must be true or false", line)
	case want == "int":
		return fmt.Sprintf("line %s must be a whole number", line)
	case got == "!!map", want == "string":
		return fmt.Sprintf("line %s must be one value, not a list or a group of settings", line)
	case got == "!!seq":
		return fmt.Sprintf("line %s can't be a list; %s", line, eachSettingAdvice)
	}
	return fmt.Sprintf("mistake on line %s; %s", line, eachSettingAdvice)
}

type syntaxMistake struct {
	parserText *regexp.Regexp
	where      string
	advice     string
}

var syntaxMistakes = []syntaxMistake{
	{regexp.MustCompile(`expected ':'`), "on", eachSettingAdvice},
	{regexp.MustCompile(`^mapping values are not`), "on or above", colonAdvice},
	{regexp.MustCompile(`^block sequence entries`), "on", listAdvice},
	{regexp.MustCompile(`^found .*escape|hexdecimal`), "on", backslashAdvice},
	{regexp.MustCompile(`unexpected end of stream`), "on or near", quotesAdvice},
	{regexp.MustCompile(`expected ',' or|expected node content`), "around", quotesAdvice},
	{regexp.MustCompile(`expected key|expected '-' indicator`), "in the group of settings around", lineUpAdvice},
}

var lineCountedFromZero = regexp.MustCompile(`expected (key|'-' indicator|',' or|node content)`)

func syntaxMessage(text string, data []byte) string {
	line := 0 // the parser gives no line for a mistake on the first one
	found := syntaxErrorLine.FindStringSubmatch(text)
	if found != nil {
		line, _ = strconv.Atoi(found[1]) //nolint:errcheck // the pattern matches only digits
		text = strings.TrimPrefix(text, found[0])
	}
	if tab := tabIndentedLine(text, data, max(line, 1)); tab > 0 {
		return fmt.Sprintf("line %d is indented with a tab; use spaces", tab)
	}
	if lineCountedFromZero.MatchString(text) {
		line++
	}
	for _, mistake := range syntaxMistakes {
		if mistake.parserText.MatchString(text) {
			return mistake.message(max(line, 1), data)
		}
	}
	if found == nil {
		return "mistake in the file; " + symbolAdvice
	}
	return fmt.Sprintf("mistake on or near line %d; %s", line, symbolAdvice)
}

func (m syntaxMistake) message(line int, data []byte) string {
	where, last := m.where, strings.Count(strings.TrimRight(string(data), "\r\n"), "\n")+1
	// The parser gives the end of the file for a quote or bracket opened on line 1 and never closed.
	if line >= last && m.advice == quotesAdvice {
		where, line = "on or before", last
	}
	return fmt.Sprintf("mistake %s line %d; %s", where, line, m.advice)
}

// tabIndentedLine is 0 when no tab caused the error: a value that starts with @ gives the same one as a tab.
func tabIndentedLine(text string, data []byte, from int) int {
	atTab, afterFrom := strings.Contains(text, "cannot start any token"), strings.Contains(text, "tab character")
	if !atTab && !afterFrom {
		return 0
	}
	for i, line := range strings.Split(string(data), "\n") {
		indent := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
		if strings.Contains(indent, "\t") && (i+1 == from || afterFrom && i+1 > from) {
			return i + 1
		}
	}
	return 0
}
