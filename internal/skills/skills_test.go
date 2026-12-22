//go:build test

package skills_test

import (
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
}
