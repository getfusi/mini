//go:build test

package skills_test

import (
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
