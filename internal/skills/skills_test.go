//go:build test

package skills_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/skills"
)

func TestAllLoadsEverySkillUnderItsDirectoryName(t *testing.T) {
	all, err := skills.All()
	if err != nil {
		t.Fatalf("All: %v", err)
	}
	if len(all) == 0 {
		t.Fatal("no skills embedded")
	}
	for _, skill := range all {
		if skill.Description == "" || strings.TrimSpace(skill.Body) == "" || strings.HasPrefix(skill.Body, "---") {
			t.Errorf("skill %s: description %q, body starts %.20q", skill.Name, skill.Description, skill.Body)
		}
	}
}

func TestGet(t *testing.T) {
	t.Run("finds tune-server", func(t *testing.T) {
		skill, found, err := skills.Get(skills.TuneServer)
		if err != nil || !found || skill.Name != skills.TuneServer {
			t.Fatalf("Get = %+v, %v, %v", skill, found, err)
		}
	})
	t.Run("a name no skill has is not found, and is not read as a path", func(t *testing.T) {
		for _, name := range []string{"nope", "", "../skills", "tune-server/../tune-server"} {
			if _, found, err := skills.Get(name); found || err != nil {
				t.Errorf("Get(%q) = found %v, err %v, want neither", name, found, err)
			}
		}
	})
}

func TestWithServer(t *testing.T) {
	skill := skills.Skill{Name: "s", Body: "do the thing"}
	t.Run("names a valid server ahead of the body", func(t *testing.T) {
		got, err := skills.WithServer(skill, "my-server_1")
		if err != nil || !strings.Contains(got, "`my-server_1`") || !strings.HasSuffix(got, skill.Body) {
			t.Errorf("WithServer = %q, %v", got, err)
		}
	})
	t.Run("without a server returns the body unchanged", func(t *testing.T) {
		if got, err := skills.WithServer(skill, ""); err != nil || got != skill.Body {
			t.Errorf("WithServer = %q, %v", got, err)
		}
	})
	t.Run("refuses a value that would add lines to the instructions", func(t *testing.T) {
		for _, server := range []string{"x\n## Rules", "a`b", "a b", "a__b"} {
			if _, err := skills.WithServer(skill, server); !errors.Is(err, skills.ErrInvalidServer) {
				t.Errorf("WithServer(%q) = %v, want ErrInvalidServer", server, err)
			}
		}
	})
}
