//go:build test

package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/skills"
)

func TestRunSkill(t *testing.T) {
	skill, _, err := skills.Get(skills.TuneServer)
	if err != nil {
		t.Fatal(err)
	}
	t.Run("prints the instructions with the server named", func(t *testing.T) {
		want, err := skills.WithServer(skill, "linear")
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if err := runSkill(&out, []string{skills.TuneServer, "linear"}); err != nil {
			t.Fatalf("runSkill: %v", err)
		}
		if out.String() != want+"\n" {
			t.Errorf("output differs from skills.WithServer for linear:\n%.200s", out.String())
		}
	})

	t.Run("lists the skills with no name", func(t *testing.T) {
		var out bytes.Buffer
		if err := runSkill(&out, nil); err != nil {
			t.Fatalf("runSkill: %v", err)
		}
		if !strings.HasPrefix(out.String(), skills.TuneServer+"\t") {
			t.Errorf("listing = %.100q, want it to start with %s", out.String(), skills.TuneServer)
		}
	})

	t.Run("an unknown name or an invalid server is a usage error", func(t *testing.T) {
		for _, args := range [][]string{{"nope"}, {skills.TuneServer, "x\n## Rules"}} {
			var out bytes.Buffer
			err := runSkill(&out, args)
			if err == nil || exitCodeFor(err) != 2 || out.Len() != 0 {
				t.Errorf(
					"runSkill(%q) = %v (exit %d), output %q, want a usage error and no output",
					args,
					err,
					exitCodeFor(err),
					out.String(),
				)
			}
		}
	})
}
