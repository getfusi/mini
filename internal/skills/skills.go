// Package skills holds the Agent Skills that mini serves to agents. Each is a SKILL.md
// (https://agentskills.io/specification), so the same file can later be served through the MCP
// Skills extension as well as a prompt.
package skills

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/getfusi/mini/internal/config"
)

// TuneServer is the skill's name. The Agent Skills format requires the directory and the
// frontmatter name to equal it, so load fails when they drift.
const TuneServer = "tune-server"

//go:embed */SKILL.md
var files embed.FS

var ErrInvalidServer = errors.New("invalid server name")

type Skill struct {
	Name        string
	Description string
	Body        string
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

// Get reports found=false for a name no embedded skill has, so an agent's name never reaches the file system.
func Get(name string) (skill Skill, found bool, err error) {
	all, err := All()
	if err != nil {
		return Skill{}, false, err
	}
	for _, candidate := range all {
		if candidate.Name == name {
			return candidate, true, nil
		}
	}
	return Skill{}, false, nil
}

// WithServer adds the server to the instructions. Only a valid server name may reach them, because the
// text is pasted into what an agent follows.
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
	if err := yaml.Unmarshal([]byte(head), &meta); err != nil {
		return Skill{}, fmt.Errorf("skill %s: frontmatter: %w", dir, err)
	}
	if meta.Name != dir || meta.Description == "" {
		return Skill{}, fmt.Errorf("skill %s: frontmatter needs name %q and a description", dir, dir)
	}
	return Skill{Name: meta.Name, Description: meta.Description, Body: strings.TrimLeft(body, "\n")}, nil
}
