package config

import "gopkg.in/yaml.v3"

func setPermissionsNode(root *yaml.Node, saved, want *PermissionsConfig) {
	if saved == nil {
		saved = &PermissionsConfig{}
	}
	permissions := childMapping(root, "permissions")
	if want.NewTools != saved.NewTools {
		setStringValue(permissions, "new_tools", string(want.NewTools))
	}
	tools := childMapping(permissions, "tools")
	// Write only the lines that change, so the others keep their place and comments.
	for _, tool := range want.ListedTools() {
		if want.Tools[tool] != saved.Tools[tool] {
			setStringValue(tools, tool, string(want.Tools[tool]))
		}
	}
	for _, tool := range saved.ListedTools() {
		if _, kept := want.Tools[tool]; !kept {
			removeMappingValue(tools, tool)
		}
	}
	removeEmptyMapping(permissions, "tools")
	removeEmptyMapping(root, "permissions")
}

func setStringValue(mapping *yaml.Node, key, value string) {
	node := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value}
	if old := mappingValue(mapping, key); old != nil {
		node.HeadComment, node.LineComment, node.FootComment = old.HeadComment, old.LineComment, old.FootComment
	}
	setMappingValue(mapping, key, node)
}
