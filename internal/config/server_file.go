package config

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"gopkg.in/yaml.v3"
)

func checkServerName(name, source string) error {
	if !ValidServerName.MatchString(name) {
		return fmt.Errorf(
			"invalid server name %q in %s: use letters, digits, - and _, with no double or trailing underscore",
			name,
			source,
		)
	}
	return nil
}

func loadServerConfig(path string) (*ServerConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	return parseServerConfig(path, data)
}

func parseServerConfig(path string, data []byte) (*ServerConfig, error) {
	name := serverNameFromPath(path)
	if server, ok := strings.CutSuffix(name, ".proj"); ok {
		return nil, fmt.Errorf(
			"%s: projection files are no longer read; move these rules under projections: in %s.yaml and delete this file",
			path,
			server,
		)
	}
	if err := checkServerName(name, path); err != nil {
		return nil, err
	}
	s, err := decodeServerFile(path, name, data)
	if err != nil {
		return nil, err
	}
	if err := s.check(path); err != nil {
		return nil, err
	}
	expandServerEnv(s, path)
	return s, nil
}

func (sc *ServerConfig) check(path string) error {
	network, err := sc.parseTimeouts(path)
	if err != nil {
		return err
	}
	if err := sc.Permissions.validate(); err != nil {
		return fmt.Errorf("invalid permissions in %s: %w", path, err)
	}
	if sc.Auth != nil && !ValidHeaderName(sc.Auth.HeaderName()) {
		return fmt.Errorf("%s: auth.header must be only a header's name, like X-API-Key", path)
	}
	if err := checkUnexpandedFields(*sc); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if err := sc.checkURLHost(); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if err := sc.resolveTransport(path); err != nil {
		return err
	}
	return sc.checkNetworkCap(path, network)
}

// checkURLHost keeps lookalike hosts out: mini compares hosts in lower case, which turns U+0130 into a plain i,
// while net/http dials that host as a different domain.
func (sc *ServerConfig) checkURLHost() error {
	u, err := url.Parse(sc.URL)
	if err != nil {
		return nil //nolint:nilerr // Connecting parses the URL the same way, so it fails before any request.
	}
	for _, char := range u.Hostname() {
		if char > unicode.MaxASCII {
			return fmt.Errorf(
				`url: the host contains %U, which is outside a-z, 0-9, "-" and "."; `+
					"check the spelling, or write the host in its xn-- form",
				char,
			)
		}
	}
	return nil
}

func (sc *ServerConfig) resolveTransport(path string) error {
	if sc.URL == "" && sc.Command == "" {
		return fmt.Errorf(
			"%s has no url or command: add url: for a server on the web, or command: for one mini starts",
			path,
		)
	}
	if err := sc.InferTransport(); err != nil {
		return fmt.Errorf("%s %w", path, err)
	}
	return nil
}

var errURLAndCommand = errors.New("has both a url and a command: keep only the one that reaches the server")

// InferTransport makes a url-only server HTTP, as mini add --url saves it, and refuses a url plus a command.
func (sc *ServerConfig) InferTransport() error {
	switch {
	case sc.Transport != "" || sc.URL == "":
		return nil
	case sc.Command != "":
		return errURLAndCommand
	}
	sc.Transport = TransportHTTP
	return nil
}

func (sc *ServerConfig) parseTimeouts(path string) (networkCap time.Duration, _ error) {
	if _, err := ParseTimeoutSpec(sc.HandshakeTimeout, 0); err != nil {
		return 0, fmt.Errorf("invalid handshake_timeout in %s: %w", path, err)
	}
	if _, err := ParseTimeoutSpec(sc.ToolTimeout, 0); err != nil {
		return 0, fmt.Errorf("invalid tool_timeout in %s: %w", path, err)
	}
	network, err := ParseTimeoutSpec(sc.HTTPClientTimeout, 0)
	if err != nil {
		return 0, fmt.Errorf("invalid http_client_timeout in %s: %w", path, err)
	}
	return network.Duration, nil
}

// checkNetworkCap runs after the transport is known, because only a URL server's requests have the cap.
func (sc *ServerConfig) checkNetworkCap(path string, network time.Duration) error {
	limit, _ := sc.ToolCallLimit() // tool_timeout "0" gives 0, which any cap passes
	if !sc.IsHTTPTransport() || network == 0 || network >= limit {
		return nil
	}
	toolLimit := sc.ToolTimeout
	if toolLimit == "" {
		toolLimit = limit.String() + ", the default"
	}
	return fmt.Errorf(
		"invalid http_client_timeout in %s: %s is shorter than tool_timeout (%s), so calls would be cut off early; raise it or delete it",
		path,
		sc.HTTPClientTimeout,
		toolLimit,
	)
}

type serverFields ServerConfig

type serverFile struct {
	serverFields `yaml:",inline"`
	Projections  yaml.Node `yaml:"projections"`
}

// UnmarshalYAML records a mistake in projections in ProjectionsErr instead of returning it, so it
// costs the server only its projections.
func (sc *ServerConfig) UnmarshalYAML(value *yaml.Node) error {
	var file serverFile
	if err := value.Decode(&file); err != nil {
		return err
	}
	if err := refuseUnknownPermissionKeys(value); err != nil {
		return err
	}
	if err := refuseInvalidHeaderNames(value); err != nil {
		return err
	}
	*sc = ServerConfig(file.serverFields)
	if file.Projections.Kind == 0 {
		return nil
	}
	sc.Projections, sc.ProjectionsErr = decodeProjections(&file.Projections)
	if se := sc.ProjectionsErr; se != nil && se.Rule == "" {
		se.Line = keyLine(value, "projections")
	}
	return nil
}

func refuseUnknownPermissionKeys(server *yaml.Node) error {
	var file struct {
		Permissions struct {
			PermissionsConfig `yaml:",inline"`
			Unknown           map[string]yaml.Node `yaml:",inline"`
		} `yaml:"permissions"`
	}
	if err := server.Decode(&file); err != nil {
		return err
	}
	unknown := file.Permissions.Unknown
	if len(unknown) == 0 {
		return nil
	}
	key := slices.Min(slices.Collect(maps.Keys(unknown)))
	shown := strconv.Quote(key)
	// A key can hold a secret, because YAML reads the missing space in {token:abc} as part of the key.
	if !ValidToolName.MatchString(key) {
		shown = fmt.Sprintf("the key on line %d", unknown[key].Line)
	}
	return fmt.Errorf(
		"permissions takes only new_tools and tools, not %s; to turn a tool off, put NAME: disabled under tools", shown,
	)
}

func refuseInvalidHeaderNames(server *yaml.Node) error {
	var file struct {
		Headers map[string]yaml.Node `yaml:"headers"`
	}
	if err := server.Decode(&file); err != nil {
		return err
	}
	var lines []string
	for name, value := range file.Headers {
		if !ValidHeaderName(name) {
			lines = append(lines, strconv.Itoa(value.Line))
		}
	}
	if len(lines) == 0 {
		return nil
	}
	return fmt.Errorf(
		"invalid header name on %s; use a name like X-API-Key, then a colon and a space",
		listLines(lines),
	)
}

var errProjectionsShape = errors.New("projections must list rules by tool name")

func resolvedNode(node *yaml.Node) *yaml.Node {
	if node.Kind == yaml.AliasNode {
		return node.Alias
	}
	return node
}

// keyLine is 0 for a key that comes through a merge.
func keyLine(mapping *yaml.Node, key string) int {
	content := resolvedNode(mapping).Content
	for i := 0; i+1 < len(content); i += 2 {
		if content[i].Value == key {
			return content[i].Line
		}
	}
	return 0
}

func projectionRules(node *yaml.Node) (map[string]yaml.Node, error) {
	var rules map[string]yaml.Node
	err := node.Decode(&rules)
	switch {
	case err == nil:
		return rules, nil
	case resolvedNode(node).Kind != yaml.MappingNode:
		return nil, errProjectionsShape
	}
	return nil, plainYAMLError(err, nil)
}

func decodeProjections(node *yaml.Node) (map[string]*ProjectionConfig, *SourceError) {
	rules, err := projectionRules(node)
	if err != nil {
		return nil, &SourceError{Err: err, Reason: err}
	}
	if rules == nil {
		return nil, nil
	}
	projections := make(map[string]*ProjectionConfig, len(rules))
	// Sorted, so a file with several mistakes reports the same one on every load.
	for _, tool := range slices.Sorted(maps.Keys(rules)) {
		rule := rules[tool]
		p, err := decodeProjection(&rule)
		if err != nil {
			return nil, &SourceError{
				Err:    fmt.Errorf("projection %s: %w", tool, err),
				Rule:   tool,
				Line:   keyLine(node, tool),
				Reason: err,
			}
		}
		projections[tool] = p
	}
	return projections, nil
}

func decodeProjection(rule *yaml.Node) (*ProjectionConfig, error) {
	var p *ProjectionConfig
	if err := rule.Decode(&p); err != nil {
		return nil, plainYAMLError(err, nil)
	}
	return p, ValidateProjection(p)
}

func (sc ServerConfig) MarshalYAML() (any, error) {
	return struct {
		serverFields `yaml:",inline"`
		Projections  map[string]*ProjectionConfig `yaml:"projections,omitempty"`
	}{serverFields(sc), sc.Projections}, nil
}

func decodeServerFile(path, name string, data []byte) (*ServerConfig, error) {
	var s ServerConfig
	if err := yaml.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("%s: %w", path, plainYAMLError(err, data))
	}
	if err := refuseUnusedSettings(data, &serverFile{}); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	s.Name = name
	if se := s.ProjectionsErr; se != nil {
		se.Path, se.ServerName, se.Err = path, name, fmt.Errorf("%s: %w", path, se.Err)
	}
	return &s, nil
}

// ReadUnexpandedServer reads a server file as written, before ${VAR} expansion.
func ReadUnexpandedServer(configDir, name string) (ServerConfig, error) {
	path, err := existingServerPath(configDir, name)
	if err != nil {
		return ServerConfig{}, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return ServerConfig{}, err
	}
	sc, err := decodeServerFile(path, serverNameFromPath(path), data)
	if err != nil {
		return ServerConfig{}, err
	}
	return *sc, nil
}

func ServerPath(configDir, name string) string {
	return filepath.Join(configDir, "servers", name+".yaml")
}

type ServerFile struct {
	SavedName string
	Path      string
}

// A miss wraps fs.ErrNotExist.
func FindServerFile(configDir, name string) (ServerFile, error) {
	paths, err := ServerDirFiles(configDir)
	if err != nil {
		return ServerFile{}, err
	}
	found := slices.IndexFunc(paths, func(p string) bool { return strings.EqualFold(serverNameFromPath(p), name) })
	if found < 0 {
		return ServerFile{}, fmt.Errorf("read %s: %w", ServerPath(configDir, name), fs.ErrNotExist)
	}
	return ServerFile{SavedName: serverNameFromPath(paths[found]), Path: paths[found]}, nil
}

func serverNameFromPath(path string) string {
	return strings.TrimSuffix(filepath.Base(path), ".yaml")
}

// ValidateServerFile checks data as a server file at path, which names the server. An unset ${VAR}
// passes, since it only has to be set where mini runs.
func ValidateServerFile(path string, data []byte) error {
	_, err := parseValidServerFile(path, data)
	return err
}

func parseValidServerFile(path string, data []byte) (*ServerConfig, error) {
	sc, err := parseServerConfig(path, data)
	if err != nil {
		return nil, err
	}
	if sc.ProjectionsErr != nil {
		return nil, sc.ProjectionsErr.Err
	}
	return sc, nil
}
