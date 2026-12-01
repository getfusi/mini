package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRenderPage_table_sitsInItsOwnScrollBox(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agents.md")
	md := "# Agents\n\n| Agent | Settings file |\n| --- | --- |\n| Codex | `~/.codex/config.toml` |\n"
	if err := os.WriteFile(
		path,
		[]byte(md),
		0o644,
	); err != nil { //fileiolint:allow docsgen is its own module and cannot import mini's internal/testutil
		t.Fatal(err)
	}

	p, err := renderPage(newMarkdown(), path, "agents")
	if err != nil {
		t.Fatal(err)
	}

	body := string(p.Body)
	open := strings.Index(body, `<div class="table-scroll" tabindex="0"><table>`)
	end := strings.Index(body, "</table></div>")
	if open < 0 || end < open {
		t.Errorf("table isn't wrapped in a scroll box:\n%s", body)
	}
}
