//go:build test

package main

import (
	"flag"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/getfusi/mini/internal/testutil"
)

var updateCLIReference = flag.Bool("update", false, "rewrite docs/reference/cli.md from the command tree")

const cliReferencePath = "../../docs/reference/cli.md"

func TestCLIReference_matchesTheCommands(t *testing.T) {
	root := newRootCmd()
	root.InitDefaultVersionFlag()
	root.InitDefaultCompletionCmd()
	got := cliReference(root)

	if *updateCLIReference {
		testutil.WriteFile(t, cliReferencePath, got)
		return
	}
	if want := string(testutil.ReadFile(t, cliReferencePath)); want != got {
		t.Errorf("docs/reference/cli.md is out of date with the commands; regenerate it with\n" +
			"  go test -tags test ./cmd/mini -run TestCLIReference -update")
	}
}

func cliReference(root *cobra.Command) string {
	var b strings.Builder
	b.WriteString("# CLI reference\n\n" +
		"<!-- Generated from the commands by TestCLIReference_matchesTheCommands in cmd/mini. Change the commands, then run\n" +
		"     go test -tags test ./cmd/mini -run TestCLIReference -update -->\n\n" +
		"Every mini command, with its arguments and flags. `mini COMMAND --help` prints the same in your terminal. " +
		"Every command also takes the `--config DIR` flag listed under [mini](#mini).\n")
	writeCommand(&b, root)
	return b.String()
}

func writeCommand(b *strings.Builder, cmd *cobra.Command) {
	fmt.Fprintf(b, "\n## %s\n\n%s\n\n```\n%s\n```\n", cmd.CommandPath(), sentence(cmd.Short), cmd.UseLine())
	if cmd.Long != "" {
		fmt.Fprintf(b, "\n%s\n", longHelp(cmd.Long))
	}
	if len(cmd.Aliases) > 0 {
		fmt.Fprintf(
			b,
			"\nAlso `%s %s`.\n",
			cmd.Parent().CommandPath(),
			strings.Join(cmd.Aliases, "`, `"+cmd.Parent().CommandPath()+" "),
		)
	}
	if cmd.Example != "" {
		fmt.Fprintf(b, "\nExamples:\n\n```bash\n%s\n```\n", dedent(cmd.Example))
	}
	writeFlags(b, cmd.LocalFlags())
	for _, sub := range cmd.Commands() {
		if sub.IsAvailableCommand() {
			writeCommand(b, sub)
		}
	}
}

func writeFlags(b *strings.Builder, flags *pflag.FlagSet) {
	var rows []string
	flags.VisitAll(func(f *pflag.Flag) {
		if f.Name != "help" && !f.Hidden {
			rows = append(rows, flagRow(f))
		}
	})
	if len(rows) > 0 {
		fmt.Fprintf(b, "\n| Flag | Description |\n|---|---|\n%s\n", strings.Join(rows, "\n"))
	}
}

func flagRow(f *pflag.Flag) string {
	kind, usage := pflag.UnquoteUsage(f)
	name := "--" + f.Name
	if f.Shorthand != "" {
		name = "-" + f.Shorthand + ", " + name
	}
	if kind != "" {
		name += " " + kind
	}
	if def := flagDefault(f); def != "" {
		usage += " (default " + def + ")"
	}
	return fmt.Sprintf("| `%s` | %s |", name, strings.ReplaceAll(usage, "|", `\|`))
}

func flagDefault(f *pflag.Flag) string {
	switch {
	case f.Name == "config": // the reader's home, not the home of whoever generated the page
		return "`" + filepath.Join("~", ".mini") + "`"
	case f.DefValue == "" || f.DefValue == "false" || f.DefValue == "0" || f.DefValue == "[]":
		return ""
	}
	return "`" + f.DefValue + "`"
}

func sentence(s string) string {
	return strings.TrimSuffix(s, ".") + "."
}

func longHelp(long string) string {
	paragraphs := strings.Split(strings.TrimSpace(long), "\n\n")
	for i, p := range paragraphs {
		paragraphs[i] = keepIndentedLines(strings.Split(p, "\n"))
	}
	return strings.Join(paragraphs, "\n\n")
}

func keepIndentedLines(lines []string) string {
	var b strings.Builder
	wasIndented := false
	for j, line := range lines {
		text := strings.TrimLeft(line, " ")
		indented := text != line
		if j > 0 && (indented || wasIndented) {
			// A hard break, so an indented "1. step" stays a line of its own instead of a Markdown list.
			b.WriteString("\\")
		}
		if j > 0 {
			b.WriteString("\n")
		}
		b.WriteString(strings.Repeat("&nbsp;", len(line)-len(text)) + text)
		wasIndented = indented
	}
	return b.String()
}

func dedent(s string) string {
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimPrefix(line, "  ")
	}
	return strings.Join(lines, "\n")
}
