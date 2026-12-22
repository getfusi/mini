// Package skills holds the Agent Skills that mini serves to agents, each a SKILL.md (https://agentskills.io/specification).
package skills

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"gopkg.in/yaml.v3"
)

//go:embed */SKILL.md
var files embed.FS

type Skill struct {
	Name        string
	Description string
	// Frontmatter holds every field of the SKILL.md header, because the MCP skills extension lists them unchanged.
	Frontmatter map[string]any
	Source      []byte
}

func (s Skill) URI() string {
	return "skill://" + s.Name + "/SKILL.md"
}

func (s Skill) Digest() string {
	sum := sha256.Sum256(s.Source)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func All() ([]Skill, error) {
	dirs, err := fs.ReadDir(files, ".")
	if err != nil {
		return nil, err
	}
	all := make([]Skill, 0, len(dirs))
	for _, dir := range dirs {
		skill, err := load(dir.Name())
		if err != nil {
			return nil, err
		}
		all = append(all, skill)
	}
	return all, nil
}

func GetByURI(uri string) (skill Skill, found bool, err error) {
	all, err := All()
	if err != nil {
		return Skill{}, false, err
	}
	for _, candidate := range all {
		if candidate.URI() == uri {
			return candidate, true, nil
		}
	}
	return Skill{}, false, nil
}

type frontmatter struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
}

func load(dir string) (Skill, error) {
	raw, err := files.ReadFile(dir + "/SKILL.md")
	if err != nil {
		return Skill{}, err
	}
	head, _, ok := strings.Cut(strings.TrimPrefix(string(raw), "---\n"), "\n---\n")
	if !ok {
		return Skill{}, fmt.Errorf("skill %s: SKILL.md has no frontmatter", dir)
	}
	var meta frontmatter
	var fields map[string]any
	if err := errors.Join(yaml.Unmarshal([]byte(head), &meta), yaml.Unmarshal([]byte(head), &fields)); err != nil {
		return Skill{}, fmt.Errorf("skill %s: frontmatter: %w", dir, err)
	}
	if meta.Name != dir || meta.Description == "" {
		return Skill{}, fmt.Errorf("skill %s: frontmatter needs name %q and a description", dir, dir)
	}
	return Skill{
		Name: meta.Name, Description: meta.Description, Frontmatter: fields, Source: raw,
	}, nil
}
