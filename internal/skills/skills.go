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

	"github.com/getfusi/mini/internal/config"
)

const TuneServer = "tune-server"

//go:embed */SKILL.md
var files embed.FS

var ErrInvalidServer = errors.New("invalid server name")

type Skill struct {
	Name        string
	Description string
	Body        string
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

func Get(name string) (skill Skill, found bool, err error) {
	return find(func(s Skill) bool { return s.Name == name })
}

func GetByURI(uri string) (skill Skill, found bool, err error) {
	return find(func(s Skill) bool { return s.URI() == uri })
}

func find(match func(Skill) bool) (Skill, bool, error) {
	all, err := All()
	if err != nil {
		return Skill{}, false, err
	}
	for _, candidate := range all {
		if match(candidate) {
			return candidate, true, nil
		}
	}
	return Skill{}, false, nil
}

func WithServer(skill Skill, server string) (string, error) {
	if server == "" {
		return skill.Body, nil
	}
	if !config.ValidServerName.MatchString(server) {
		return "", ErrInvalidServer
	}
	return fmt.Sprintf("Server to tune: `%s`.\n\n%s", server, skill.Body), nil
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
	head, body, ok := strings.Cut(strings.TrimPrefix(string(raw), "---\n"), "\n---\n")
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
		Name: meta.Name, Description: meta.Description, Body: strings.TrimLeft(body, "\n"),
		Frontmatter: fields, Source: raw,
	}, nil
}
