package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/getfusi/mini/internal/fileio"
)

func EncodeServerFile(sc ServerConfig) ([]byte, error) {
	return encodeServerYAML(sc)
}

// CreateServerFile refuses to replace an existing file (fs.ErrExist) and to write one that wouldn't load.
func CreateServerFile(configDir string, sc ServerConfig) (string, error) {
	data, err := EncodeServerFile(sc)
	if err != nil {
		return "", err
	}
	return CreateServerFileData(configDir, sc.Name, data)
}

// CreateServerFileData is CreateServerFile for a file already written, comments and all.
func CreateServerFileData(configDir, name string, data []byte) (string, error) {
	if err := checkServerName(name, "the request"); err != nil {
		return "", err
	}
	path := ServerPath(configDir, name)
	if err := ValidateServerFile(path, data); err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", fmt.Errorf("write %s: %w", path, err)
	}
	if err := fileio.CreateFile(path, data, 0o600); err != nil {
		return "", fmt.Errorf("write %s: %w", path, err)
	}
	return path, nil
}

type ServerFileChange struct {
	Permissions *PermissionsConfig
	// A nil rule removes the tool's.
	Projections map[string]*ProjectionConfig
}

var errSharedSettings = errors.New(
	"these settings can't be changed on their own, because the file uses a YAML anchor or merge key",
)

var ErrServerFileInvalid = errors.New("the server file does not load")

// EditServerFile returns the settings as saved, which is current itself when nothing changed. change runs again if the
// file changes meanwhile, so it must not have side effects.
func EditServerFile(
	configDir, name string, change func(current *ServerConfig) (ServerFileChange, error),
) (*ServerConfig, error) {
	path, err := existingServerPath(configDir, name)
	if err != nil {
		return nil, err
	}
	var saved *ServerConfig
	_, err = fileio.EditFile(fileio.EditParams{Path: path, Edit: func(data []byte) ([]byte, error) {
		current, loadErr := parseValidServerFile(path, data)
		if loadErr != nil {
			return nil, fmt.Errorf("%w: %w", ErrServerFileInvalid, loadErr)
		}
		c, changeErr := change(current)
		if changeErr != nil {
			return nil, changeErr
		}
		edited, after, editErr := c.apply(path, data, current)
		saved = after
		return edited, editErr
	}})
	if err != nil {
		return nil, err
	}
	return saved, nil
}

func (c ServerFileChange) apply(path string, data []byte, current *ServerConfig) ([]byte, *ServerConfig, error) {
	doc, err := parseServerDocument(data)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", path, err)
	}
	want, err := c.edit(doc.Content[0], current)
	if err != nil {
		return nil, nil, err
	}
	if want.sameSettings(current) {
		return data, current, nil
	}
	edited, err := encodeServerYAML(doc)
	if err != nil {
		return nil, nil, err
	}
	// Editing a key can't account for what an anchor or merge key carries, so load the result and compare it.
	saved, err := parseValidServerFile(path, edited)
	if err != nil || !saved.sameSettings(want) {
		return nil, nil, errSharedSettings
	}
	return edited, saved, nil
}

func (c ServerFileChange) edit(root *yaml.Node, current *ServerConfig) (*ServerConfig, error) {
	want := *current
	if c.Permissions != nil && !c.Permissions.SameAs(current.Permissions) {
		want.Permissions = c.Permissions
		setPermissionsNode(root, current.Permissions, c.Permissions)
	}
	projections, err := editProjections(root, current.Projections, c.Projections)
	want.Projections = projections
	return &want, err
}

func (sc *ServerConfig) sameSettings(other *ServerConfig) bool {
	a, b := *sc, *other
	if !a.Permissions.SameAs(b.Permissions) || !maps.EqualFunc(a.Projections, b.Projections, sameRule) {
		return false
	}
	a.Permissions, b.Permissions, a.Projections, b.Projections = nil, nil, nil, nil
	return reflect.DeepEqual(a, b)
}

// ReplaceServerKey sets a top-level key of a server file, or removes it when value is nil. The result
// isn't checked to load: test fixtures use it to write broken files on purpose.
func ReplaceServerKey(data []byte, key string, value *yaml.Node) ([]byte, error) {
	doc, err := parseServerDocument(data)
	if err != nil {
		return nil, err
	}
	if value == nil {
		removeMappingValue(doc.Content[0], key)
	} else {
		setMappingValue(doc.Content[0], key, value)
	}
	return encodeServerYAML(doc)
}

// PrependServerComment adds comment lines at the top of a server file, each prefixed with "# ".
func PrependServerComment(data []byte, comment string) ([]byte, error) {
	doc, err := parseServerDocument(data)
	if err != nil {
		return nil, err
	}
	doc.HeadComment = strings.Join(slices.DeleteFunc(
		[]string{CommentLines(comment), doc.HeadComment},
		func(c string) bool { return c == "" },
	), "\n")
	return encodeServerYAML(doc)
}

// CommentLines is text as YAML comment lines, as PrependServerComment writes them.
func CommentLines(text string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight("# "+line, " ")
	}
	return strings.Join(lines, "\n")
}

func parseServerDocument(data []byte) (*yaml.Node, error) {
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	var doc, extra yaml.Node
	if err := decoder.Decode(&doc); err != nil {
		return nil, err
	}
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, errors.New("the server file holds more than one YAML document")
	}
	if len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, errors.New("the server file is not a YAML mapping")
	}
	return &doc, nil
}

func encodeServerYAML(v any) ([]byte, error) {
	var out bytes.Buffer
	encoder := yaml.NewEncoder(&out)
	encoder.SetIndent(4)
	if err := encoder.Encode(v); err != nil {
		return nil, err
	}
	if err := encoder.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func mappingValue(node *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			return node.Content[i+1]
		}
	}
	return nil
}

func childMapping(node *yaml.Node, key string) *yaml.Node {
	child := mappingValue(node, key)
	if child == nil || child.Kind != yaml.MappingNode {
		child = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		setMappingValue(node, key, child)
	}
	return child
}

func removeEmptyMapping(node *yaml.Node, key string) {
	if child := mappingValue(node, key); child != nil && len(child.Content) == 0 {
		removeMappingValue(node, key)
	}
}

func setMappingValue(node *yaml.Node, key string, value *yaml.Node) {
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			node.Content[i+1] = value
			return
		}
	}
	node.Content = append(node.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, value)
}

func removeMappingValue(node *yaml.Node, key string) {
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			node.Content = append(node.Content[:i], node.Content[i+2:]...)
			return
		}
	}
}
