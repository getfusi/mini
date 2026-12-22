package config

import (
	"fmt"
	"maps"
	"reflect"

	"gopkg.in/yaml.v3"
)

type projectionEdit struct {
	path, tool string
	requested  *ProjectionConfig
}

func (e projectionEdit) apply(data []byte) ([]byte, error) {
	before, doc, err := parseEditableServerFile(e.path, data)
	if err != nil {
		return nil, err
	}
	want, err := setProjectionNode(doc.Content[0], e.tool, keepAlias(e.requested, before.Projections[e.tool]))
	if err != nil {
		return nil, err
	}
	if want.Equal(before.Projections[e.tool]) {
		return data, nil
	}
	edited, err := encodeServerYAML(doc)
	if err != nil {
		return nil, err
	}
	return edited, e.checkOnlyTheRuleChanged(edited, before, want)
}

// checkOnlyTheRuleChanged loads the edited file, since rules can reach projections: through YAML merge
// keys and anchors, which editing one key can't account for.
func (e projectionEdit) checkOnlyTheRuleChanged(
	edited []byte,
	before *ServerConfig,
	want *ProjectionConfig,
) error {
	after, err := parseValidServerFile(e.path, edited)
	if err != nil {
		return fmt.Errorf("the edited server file would not load: %w", err)
	}
	if !reflect.DeepEqual(after.Projections[e.tool], want) {
		return fmt.Errorf(
			"the rule for %s comes through a YAML merge key or anchor, which a save can't change",
			e.tool,
		)
	}
	if !sameRulesExcept(before.Projections, after.Projections, e.tool) {
		return fmt.Errorf(
			"saving %s would also change other tools' rules, which come through a YAML merge key or anchor",
			e.tool,
		)
	}
	return nil
}

func parseEditableServerFile(path string, data []byte) (*ServerConfig, *yaml.Node, error) {
	sc, err := parseValidServerFile(path, data)
	if err != nil {
		return nil, nil, fmt.Errorf("the server file does not load: %w", err)
	}
	doc, err := parseServerDocument(data)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", path, err)
	}
	return sc, doc, nil
}

// keepAlias carries the saved alias onto the new rule: the alias is the user's, written in the file,
// so replacing a rule without naming it must not rename the tool.
func keepAlias(requested, saved *ProjectionConfig) *ProjectionConfig {
	if saved == nil || saved.Alias == "" {
		return requested
	}
	if requested == nil {
		return &ProjectionConfig{Alias: saved.Alias}
	}
	rule := *requested
	if rule.Alias == "" {
		rule.Alias = saved.Alias
	}
	return &rule
}

// setProjectionNode returns the rule as the file will hold it: written YAML leaves out empty lists and maps.
func setProjectionNode(root *yaml.Node, tool string, rule *ProjectionConfig) (*ProjectionConfig, error) {
	projections := mappingValue(root, "projections")
	if projections == nil || projections.Kind != yaml.MappingNode {
		projections = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		setMappingValue(root, "projections", projections)
	}
	if rule == nil {
		removeMappingValue(projections, tool)
		if len(projections.Content) == 0 {
			removeMappingValue(root, "projections")
		}
		return nil, nil
	}
	var node yaml.Node
	if err := node.Encode(rule); err != nil {
		return nil, err
	}
	setMappingValue(projections, tool, &node)
	var written *ProjectionConfig
	if err := node.Decode(&written); err != nil {
		return nil, err
	}
	return written, nil
}

func sameRulesExcept(before, after map[string]*ProjectionConfig, tool string) bool {
	before, after = maps.Clone(before), maps.Clone(after)
	delete(before, tool)
	delete(after, tool)
	return maps.EqualFunc(before, after, func(a, b *ProjectionConfig) bool { return reflect.DeepEqual(a, b) })
}
