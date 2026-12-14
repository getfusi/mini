package server

import (
	"encoding/json"

	"github.com/getfusi/mini/internal/transport"
)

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
