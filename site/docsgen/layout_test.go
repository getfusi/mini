package main

import (
	"bytes"
	"strings"
	"testing"
)

var testPages = []page{
	{Slug: "README", Title: "mini"},
	{Slug: "agents", Title: "Agents", Description: "Connect Claude Code & Codex."},
	{Slug: "privacy", Title: "Privacy"},
	{Slug: "reference/cli", Title: "CLI reference", Section: "Reference"},
}

func renderLayout(t *testing.T, slug string) string {
	t.Helper()
	for _, p := range testPages {
		if p.Slug == slug {
			var out bytes.Buffer
			if err := docTemplate.Execute(&out, layoutData{Page: p, Pages: testPages}); err != nil {
				t.Fatal(err)
			}
			return out.String()
		}
	}
	t.Fatalf("no test page %q", slug)
	return ""
}

func TestLayout_middlePage_linksBothNeighbors(t *testing.T) {
	got := renderLayout(t, "agents")

	for _, want := range []string{
		`<a class="prev" href="/docs/" rel="prev"><span>Previous</span> Overview</a>`,
		`<a class="next" href="/docs/privacy/" rel="next"><span>Next</span> Privacy</a>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("page is missing %s", want)
		}
	}
}

func TestLayout_firstAndLastPages_linkOnlyTheNeighborTheyHave(t *testing.T) {
	first, last := renderLayout(t, "README"), renderLayout(t, "reference/cli")

	if strings.Contains(first, `rel="prev"`) || !strings.Contains(first, `rel="next"`) {
		t.Error("the first page should link only to the next page")
	}
	if strings.Contains(last, `rel="next"`) || !strings.Contains(last, `rel="prev"`) {
		t.Error("the last page should link only to the previous page")
	}
}

func TestLayout_phoneMenu_namesAndMarksTheCurrentPage(t *testing.T) {
	got := renderLayout(t, "agents")

	menu := got[strings.Index(got, `<details class="docs-menu">`):strings.Index(got, `</details>`)]
	if !strings.Contains(menu, `<summary><span class="docs-menu-kicker">Docs</span> Agents</summary>`) {
		t.Errorf("menu summary doesn't name the current page:\n%s", menu)
	}
	if !strings.Contains(menu, `<a href="/docs/agents/" aria-current="page">Agents</a>`) ||
		strings.Count(menu, `aria-current`) != 1 {
		t.Errorf("menu should mark only the current page:\n%s", menu)
	}
}

func TestLayout_sectionPage_isListedUnderItsSectionTitle(t *testing.T) {
	got := renderLayout(t, "reference/cli")

	nav := got[strings.Index(got, `<nav class="docs-nav"`):strings.Index(got, `<details class="docs-menu">`)]
	section := strings.Index(nav, `<p class="docs-nav-section">Reference</p>`)
	link := strings.Index(nav, `<a href="/docs/reference/cli/" aria-current="page">CLI reference</a>`)
	if section < 0 || link < section || strings.Index(nav, `/docs/privacy/`) > section {
		t.Errorf("sidebar should list the top pages, then Reference with its page under it:\n%s", nav)
	}
}

func TestLayout_head_describesThePageForSearchAndLinkPreviews(t *testing.T) {
	got := renderLayout(t, "agents")

	for _, want := range []string{
		`<meta name="description" content="Connect Claude Code &amp; Codex.">`,
		`<meta property="og:description" content="Connect Claude Code &amp; Codex.">`,
		`<meta property="og:title" content="Agents · mini docs">`,
		`<link rel="canonical" href="https://mini.getfusi.com/docs/agents/">`,
		`<meta property="og:image" content="https://mini.getfusi.com/og.png">`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("head is missing %s", want)
		}
	}
}

func TestLayout_generatedPage_pointsEditsAtItsSource(t *testing.T) {
	got := renderLayout(t, "reference/cli")

	want := `<a href="https://github.com/getfusi/mini/tree/main/cmd/mini">Generated from the commands in cmd/mini</a>`
	if !strings.Contains(got, want) || strings.Contains(got, "docs/reference/cli.md") {
		t.Errorf("a generated page should send edits to its source, not its Markdown:\n%s", got)
	}
}
