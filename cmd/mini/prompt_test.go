//go:build test

package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/skills"
)

func TestRunPrompt(t *testing.T) {
	skill, _, err := skills.Get(skills.TuneServer)
	if err != nil {
		t.Fatal(err)
	}
	t.Run("prints the text the prompt serves over MCP", func(t *testing.T) {
		want, err := skills.WithServer(skill, "linear")
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if err := runPrompt(&out, []string{skills.TuneServer, "linear"}); err != nil {
			t.Fatalf("runPrompt: %v", err)
		}
		if out.String() != want+"\n" {
			t.Errorf("output differs from skills.WithServer for linear:\n%.200s", out.String())
		}
	})

	t.Run("lists the prompts with no name", func(t *testing.T) {
		var out bytes.Buffer
		if err := runPrompt(&out, nil); err != nil {
			t.Fatalf("runPrompt: %v", err)
		}
		if !strings.HasPrefix(out.String(), skills.TuneServer+"\t") {
			t.Errorf("listing = %.100q, want it to start with %s", out.String(), skills.TuneServer)
		}
	})

	t.Run("an unknown name or an invalid server is a usage error", func(t *testing.T) {
		for _, args := range [][]string{{"nope"}, {skills.TuneServer, "x\n## Rules"}} {
			var out bytes.Buffer
			err := runPrompt(&out, args)
			if err == nil || exitCodeFor(err) != 2 || out.Len() != 0 {
				t.Errorf(
					"runPrompt(%q) = %v (exit %d), output %q, want a usage error and no output",
					args,
					err,
					exitCodeFor(err),
					out.String(),
				)
			}
		}
	})
}
