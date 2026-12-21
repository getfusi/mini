package config

import (
	"errors"
	"fmt"
	"reflect"
	"slices"

	"gopkg.in/yaml.v3"

	"github.com/getfusi/mini/internal/fileio"
)

type SavePermissionsParams struct {
	ConfigDir, ServerName string
	NewTools              NewTools
	// Listed is the list the mode applies: see PermissionsConfig.Listed.
	Listed []string
	// Loaded is what the caller last saw in the file; the save is refused with ErrPermissionsChanged if it differs.
	Loaded LoadedPermissions
}

type LoadedPermissions struct {
	NewTools NewTools
	Listed   []string
}

var ErrPermissionsChanged = errors.New("the file's permissions changed since they were loaded")

// SaveServerPermissions replaces the file's permissions and keeps the rest of it, including the comments
// outside the permissions it rewrites. It returns the permissions as saved.
func SaveServerPermissions(p SavePermissionsParams) (PermissionsConfig, error) {
	want, err := savedPermissions(p.NewTools, p.Listed)
	if err != nil {
		return PermissionsConfig{}, err
	}
	path, err := existingServerPath(p.ConfigDir, p.ServerName)
	if err != nil {
		return PermissionsConfig{}, err
	}
	loaded, err := savedPermissions(p.Loaded.NewTools, p.Loaded.Listed)
	if err != nil {
		return PermissionsConfig{}, err
	}
	return editPermissions(path, func(current *PermissionsConfig) (PermissionsConfig, error) {
		if !sameToolsIgnoringOrderAndCase(current, loaded) {
			return PermissionsConfig{}, ErrPermissionsChanged
		}
		return want, nil
	})
}

type HideToolsParams struct {
	ConfigDir, ServerName string
	Tools                 []string
}

// HideToolsInServerFile hides tools and returns the permissions as saved.
func HideToolsInServerFile(p HideToolsParams) (PermissionsConfig, error) {
	path, err := existingServerPath(p.ConfigDir, p.ServerName)
	if err != nil {
		return PermissionsConfig{}, err
	}
	return editPermissions(path, func(current *PermissionsConfig) (PermissionsConfig, error) {
		return savedPermissions(current.AfterHiding(p.Tools))
	})
}

// editPermissions gives change the permissions read inside the edit, because working from an earlier read would
// overwrite a hand edit saved in between.
func editPermissions(
	path string, change func(current *PermissionsConfig) (PermissionsConfig, error),
) (PermissionsConfig, error) {
	var want PermissionsConfig
	_, err := fileio.EditFile(fileio.EditParams{Path: path, Edit: func(data []byte) ([]byte, error) {
		before, doc, err := parseEditableServerFile(path, data)
		if err != nil {
			return nil, err
		}
		if want, err = change(before.Permissions); err != nil {
			return nil, err
		}
		if samePermissions(before.Permissions, want) {
			return data, nil
		}
		return permissionsEdit{path: path, want: want}.apply(before, doc)
	}})
	if err != nil {
		return PermissionsConfig{}, err
	}
	return want, nil
}

func savedPermissions(mode NewTools, listed []string) (PermissionsConfig, error) {
	if err := (&PermissionsConfig{NewTools: mode}).validate(); err != nil {
		return PermissionsConfig{}, err
	}
	names := dedupeFold(listed)
	if mode == NewToolsHidden {
		return PermissionsConfig{NewTools: NewToolsHidden, Visible: names}, nil
	}
	return PermissionsConfig{Hidden: names}, nil
}

type permissionsEdit struct {
	path string
	want PermissionsConfig
}

func (e permissionsEdit) apply(before *ServerConfig, doc *yaml.Node) ([]byte, error) {
	if err := setPermissionsNode(doc.Content[0], e.want); err != nil {
		return nil, err
	}
	edited, err := encodeServerYAML(doc)
	if err != nil {
		return nil, err
	}
	return edited, e.checkOnlyPermissionsChanged(edited, before)
}

// checkOnlyPermissionsChanged loads the edited file, since a merge key or anchor can carry permissions
// that editing their keys can't account for.
func (e permissionsEdit) checkOnlyPermissionsChanged(edited []byte, before *ServerConfig) error {
	after, err := parseValidServerFile(e.path, edited)
	if err != nil {
		return fmt.Errorf("the edited server file would not load: %w", err)
	}
	if !samePermissions(after.Permissions, e.want) {
		return fmt.Errorf("its tool permissions come through a YAML merge key or anchor, which a save can't change")
	}
	before.Permissions, after.Permissions = nil, nil
	if !reflect.DeepEqual(before, after) {
		return fmt.Errorf("saving tool permissions would change other settings, which come through a YAML anchor")
	}
	return nil
}

func samePermissions(saved *PermissionsConfig, want PermissionsConfig) bool {
	return saved.NewToolsMode() == want.NewToolsMode() &&
		slices.Equal(nonNil(saved.Listed()), nonNil(want.Listed()))
}

func sameToolsIgnoringOrderAndCase(saved *PermissionsConfig, other PermissionsConfig) bool {
	if saved.NewToolsMode() != other.NewToolsMode() {
		return false
	}
	a, b := saved.Listed(), other.Listed()
	return len(dedupeFold(a)) == len(dedupeFold(b)) &&
		!slices.ContainsFunc(a, func(n string) bool { return !containsFold(b, n) }) &&
		!slices.ContainsFunc(b, func(n string) bool { return !containsFold(a, n) })
}

func setPermissionsNode(root *yaml.Node, want PermissionsConfig) error {
	permissions := mappingValue(root, "permissions")
	if permissions == nil || permissions.Kind != yaml.MappingNode {
		permissions = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		setMappingValue(root, "permissions", permissions)
	}
	fields := []struct {
		key   string
		value any
		set   bool
	}{
		{"new_tools", string(want.NewTools), want.NewTools != ""},
		{"hidden", want.Hidden, len(want.Hidden) > 0},
		{"visible", want.Visible, len(want.Visible) > 0},
	}
	for _, f := range fields {
		if !f.set {
			removeMappingValue(permissions, f.key)
			continue
		}
		if err := setEncodedValue(permissions, f.key, f.value); err != nil {
			return err
		}
	}
	if len(permissions.Content) == 0 {
		removeMappingValue(root, "permissions")
	}
	return nil
}

// setEncodedValue replaces a key's value where it stands, so the key keeps its place and the comment above it.
func setEncodedValue(mapping *yaml.Node, key string, value any) error {
	var node yaml.Node
	if err := node.Encode(value); err != nil {
		return err
	}
	setMappingValue(mapping, key, &node)
	return nil
}

func nonNil(names []string) []string {
	if names == nil {
		return []string{}
	}
	return names
}

func dedupeFold(names []string) []string {
	out := []string{}
	for _, name := range names {
		if name == "" || containsFold(out, name) {
			continue
		}
		out = append(out, name)
	}
	return out
}
