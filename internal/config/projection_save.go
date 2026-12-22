package config

import (
	"maps"
	"reflect"
	"slices"

	"gopkg.in/yaml.v3"
)

func editProjections(
	root *yaml.Node,
	saved, changes map[string]*ProjectionConfig,
) (map[string]*ProjectionConfig, error) {
	want := make(map[string]*ProjectionConfig)
	maps.Copy(want, saved)
	for _, tool := range slices.Sorted(maps.Keys(changes)) {
		if changes[tool] == nil {
			removeProjectionNode(root, tool)
			delete(want, tool)
			continue
		}
		node, written, err := encodeRule(changes[tool])
		if err != nil {
			return nil, err
		}
		// Write out an equal rule that uses an alias, because the same save may replace the rule its anchor is on.
		if !sameRule(written, saved[tool]) || hasAlias(projectionNode(root, tool)) {
			setProjectionNode(root, tool, node)
			want[tool] = written
		}
	}
	return want, nil
}

func encodeRule(rule *ProjectionConfig) (*yaml.Node, *ProjectionConfig, error) {
	var node yaml.Node
	if err := node.Encode(rule); err != nil {
		return nil, nil, err
	}
	// Read it back, because written YAML leaves out empty lists and maps.
	var written *ProjectionConfig
	err := node.Decode(&written)
	return &node, written, err
}

func projectionNode(root *yaml.Node, tool string) *yaml.Node {
	if projections := mappingValue(root, "projections"); projections != nil {
		return mappingValue(projections, tool)
	}
	return nil
}

func setProjectionNode(root *yaml.Node, tool string, rule *yaml.Node) {
	projections := mappingValue(root, "projections")
	if projections == nil || projections.Kind != yaml.MappingNode {
		projections = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		setMappingValue(root, "projections", projections)
	}
	setMappingValue(projections, tool, rule)
}

func removeProjectionNode(root *yaml.Node, tool string) {
	projections := mappingValue(root, "projections")
	if projections == nil {
		return
	}
	removeMappingValue(projections, tool)
	if len(projections.Content) == 0 {
		removeMappingValue(root, "projections")
	}
}

func hasAlias(node *yaml.Node) bool {
	return node != nil && (node.Kind == yaml.AliasNode || slices.ContainsFunc(node.Content, hasAlias))
}

func sameRule(a, b *ProjectionConfig) bool { return reflect.DeepEqual(a, b) }
