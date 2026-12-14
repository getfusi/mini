package server

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/getfusi/mini/internal/registry"
	"github.com/getfusi/mini/internal/toolresult"
	"github.com/getfusi/mini/internal/transport"
)

func upstreamToolSchemas(entries []*registry.ToolEntry) ([]map[string]any, error) {
	out := make([]map[string]any, 0, len(entries))
	for _, e := range entries {
		if cardOnly(e.Def) {
			continue
		}
		schema, err := proxyUpstreamToolSchema(e)
		if err != nil {
			return nil, err
		}
		out = append(out, schema)
	}
	return out, nil
}

func proxyUpstreamToolSchema(e *registry.ToolEntry) (map[string]any, error) {
	m, err := e.Def.ToMap()
	if err != nil {
		return nil, fmt.Errorf("tool %q: %w", e.FullName, err)
	}
	withoutCardDeclaration(m)
	m["name"] = e.Server + "__" + e.ToolName.Name()
	m["inputSchema"] = proxyInputSchema(e)
	toolresult.AdaptOutputSchema(m)
	prefixDisplayTitles(m, e.Server)
	return m, nil
}

// mini does not serve ui:// resources, so a card declared by an upstream tool cannot load
// in a client; the client shows "Unable to reach mini" instead of the tool's text result.
// See getfusi/mini#51.
func withoutCardDeclaration(tool map[string]any) {
	meta, ok := tool["_meta"].(map[string]any)
	if !ok {
		return
	}
	delete(meta, "ui/resourceUri")
	delete(meta, "openai/outputTemplate")
	if ui, ok := meta["ui"].(map[string]any); ok {
		delete(ui, "resourceUri")
		if len(ui) == 0 {
			delete(meta, "ui")
		}
	}
	if len(meta) == 0 {
		delete(tool, "_meta")
	}
}

func cardOnly(def transport.ToolDefinition) bool {
	var meta map[string]any
	if json.Unmarshal(def.Meta, &meta) != nil {
		return false
	}
	if meta["openai/visibility"] == "private" {
		return true
	}
	ui, _ := meta["ui"].(map[string]any)
	visibility, ok := ui["visibility"].([]any)
	return ok && !audiencesInclude(visibility, "model")
}

func audiencesInclude(audiences []any, want string) bool {
	for _, audience := range audiences {
		if audience == want {
			return true
		}
	}
	return false
}

func prefixDisplayTitles(tool map[string]any, server string) {
	// Clients prefer title, then annotations.title, over the namespaced name.
	prefixTitle(tool, server)
	if annotations, ok := tool["annotations"].(map[string]any); ok {
		prefixTitle(annotations, server)
	}
}

func prefixTitle(holder map[string]any, server string) {
	if title, ok := holder["title"].(string); ok && title != "" {
		holder["title"] = server + ": " + title
	}
}

func proxyInputSchema(e *registry.ToolEntry) map[string]any {
	schema := parseSchema(e.Def.InputSchema, defaultObjectSchema)
	if !acceptsMiniControl(schema) {
		return schema
	}
	if _, hasType := schema["type"]; !hasType {
		schema["type"] = "object"
	}
	schemaProperties(schema)["__mini"] = miniInputControlSchema()
	return schema
}

func schemaProperties(schema map[string]any) map[string]any {
	properties, ok := schema["properties"].(map[string]any)
	if !ok {
		properties = map[string]any{}
		schema["properties"] = properties
	}
	return properties
}

func acceptsMiniControl(schema map[string]any) bool {
	// Closed referenced or composed objects can reject a root-level __mini.
	for _, key := range []string{"$ref", "allOf", "anyOf", "oneOf"} {
		if _, ok := schema[key]; ok {
			return false
		}
	}
	objectType, hasType := schema["type"]
	return !hasType || objectType == "object"
}

func miniInputControlSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"projection": map[string]any{
				"type": "string",
				"enum": []string{"default", "raw"},
			},
		},
		"additionalProperties": false,
	}
}

func parseSchema(raw json.RawMessage, fallback func() map[string]any) map[string]any {
	if !json.Valid(raw) {
		return fallback()
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var m map[string]any
	if err := decoder.Decode(&m); err != nil || m == nil {
		return fallback()
	}
	return m
}

func defaultObjectSchema() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{}}
}
