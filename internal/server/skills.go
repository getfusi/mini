package server

import (
	"encoding/json"
	"fmt"

	"github.com/getfusi/mini/internal/skills"
)

// mini serves its own skills through the MCP skills extension (SEP-2640).
// https://github.com/modelcontextprotocol/ext-skills/blob/main/specification/beta/skills.mdx
const skillsExtension = "io.modelcontextprotocol/skills"

type skillFile struct {
	URI    string `json:"uri"`
	Digest string `json:"digest"`
	Size   int    `json:"size"`
}

type skillEntry struct {
	URI         string         `json:"uri"`
	Frontmatter map[string]any `json:"frontmatter"`
	Resources   []skillFile    `json:"resources"`
}

func newSkillEntry(skill skills.Skill) skillEntry {
	return skillEntry{
		URI:         skill.URI(),
		Frontmatter: skill.Frontmatter,
		Resources:   []skillFile{{URI: skill.URI(), Digest: skill.Digest(), Size: len(skill.Source)}},
	}
}

func handleSkillsList() (any, error) {
	all, err := skills.All()
	if err != nil {
		return nil, err
	}
	entries := make([]skillEntry, 0, len(all))
	for _, skill := range all {
		entries = append(entries, newSkillEntry(skill))
	}
	return map[string]any{"skills": entries}, nil
}

func handleSkillsGet(params json.RawMessage) (any, error) {
	skill, err := skillAt(params, "skills/get")
	if err != nil {
		return nil, err
	}
	return map[string]any{"skill": newSkillEntry(skill)}, nil
}

// mini has no resources besides its skills' files, and the extension lets a server leave them unlisted.
func handleResourcesList() (any, error) {
	return map[string]any{"resources": []any{}}, nil
}

func handleResourcesRead(params json.RawMessage) (any, error) {
	skill, err := skillAt(params, "resources/read")
	if err != nil {
		return nil, err
	}
	content := map[string]any{"uri": skill.URI(), "mimeType": "text/markdown", "text": string(skill.Source)}
	return map[string]any{"contents": []any{content}}, nil
}

func skillAt(params json.RawMessage, method string) (skills.Skill, error) {
	var p struct {
		URI string `json:"uri"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return skills.Skill{}, fmt.Errorf("%w: %s: %w", errInvalidParams, method, err)
	}
	skill, found, err := skills.GetByURI(p.URI)
	if err != nil {
		return skills.Skill{}, err
	}
	if !found {
		return skills.Skill{}, fmt.Errorf("%w: no skill file at that uri; skills/list lists them", errInvalidParams)
	}
	return skill, nil
}
