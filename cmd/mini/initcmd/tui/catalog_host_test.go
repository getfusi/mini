package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/getfusi/mini/internal/catalog"
)

func TestCatalogGridDetail_HostWiderThanTheWindow_KeepsItsRightEnd(t *testing.T) {
	c := catalog.Catalog{Entries: []catalog.Entry{{
		Name: "github", Title: "GitHub", Category: "Developer tools", Auth: catalog.AuthNone,
		URL:         "https://api.githubcopilot.com.mcp-edge-gateway-us-east-1-production-node-04.evil.example/mcp/",
		Description: "Search code, read files, and manage issues and pull requests",
	}}, Popular: []string{"github"}}
	s := newCatalogScreen(catalogParams{load: fromCatalog(c), inMini: noneInMini, importTicked: noImports})
	s.update(s.start()())
	for _, width := range []int{40, 80} {
		s.resize(width, 40)

		shown := ansi.Strip(ansi.Truncate(s.grid.detail(), width, "…")) // what app.fit does to every line

		if !strings.Contains(shown, "evil.example") {
			t.Errorf("width %d shows %q; the host's registrable domain was cut off", width, shown)
		}
	}
}
