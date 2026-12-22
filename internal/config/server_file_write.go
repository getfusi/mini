package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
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
	// Permissions nil keeps the file's.
	Permissions *PermissionsConfig
	// Projections holds each tool's new rule; nil removes it. Tools left out keep theirs.
	Projections map[string]*ProjectionConfig
}

// EditServerFile saves what change returns for the file's current settings, all of it or nothing, and returns the file
// as saved. Other values and comments stay; an edited file's layout is re-encoded. change runs again if the file
// changes meanwhile, so it must not have side effects.
func EditServerFile(
	configDir, name string, change func(current *ServerConfig) (ServerFileChange, error),
) (*ServerConfig, error) {
	path, err := existingServerPath(configDir, name)
	if err != nil {
		return nil, err
	}
	var saved *ServerConfig
	_, err = fileio.EditFile(fileio.EditParams{Path: path, Edit: func(data []byte) ([]byte, error) {
		current, _, parseErr := parseEditableServerFile(path, data)
		if parseErr != nil {
			return nil, parseErr
		}
		c, changeErr := change(current)
		if changeErr != nil {
			return nil, changeErr
		}
		edited, after, editErr := c.apply(path, data)
		saved = after
		return edited, editErr
	}})
	if err != nil {
		return nil, err
	}
	return saved, nil
}

func (c ServerFileChange) apply(path string, data []byte) ([]byte, *ServerConfig, error) {
	var err error
	if c.Permissions != nil {
		if data, err = (permissionsEdit{path: path, want: *c.Permissions}).apply(data); err != nil {
			return nil, nil, err
		}
	}
	for _, tool := range slices.Sorted(maps.Keys(c.Projections)) {
		edit := projectionEdit{path: path, tool: tool, requested: c.Projections[tool]}
		if data, err = edit.apply(data); err != nil {
			return nil, nil, err
		}
	}
	saved, err := parseValidServerFile(path, data)
	return data, saved, err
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
