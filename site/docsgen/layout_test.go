package main

import (
	"bytes"
	"strings"
	"testing"
)

var testPages = []page{
	{Slug: "README", Title: "mini"},
	{Slug: "agents", Title: "Agents"},
	{Slug: "privacy", Title: "Privacy"},
}

func renderLayout(t *testing.T, slug string) string {
	t.Helper()
	for _, p := range testPages {
		if p.Slug == slug {
			var out bytes.Buffer
			if err := layout.Execute(&out, layoutData{Page: p, Pages: testPages}); err != nil {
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
	first, last := renderLayout(t, "README"), renderLayout(t, "privacy")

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
