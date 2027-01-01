package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func writeFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(
			path,
			[]byte(body),
			0o644,
		); err != nil { //fileiolint:allow docsgen is its own module and can't import internal/testutil
			t.Fatal(err)
		}
	}
	return dir
}

func render(t *testing.T, slug, md string) page {
	t.Helper()
	return renderAmong(t, md, []string{slug})
}

func renderAmong(t *testing.T, md string, slugs []string) page {
	t.Helper()
	docsDir := writeFiles(t, map[string]string{slugs[0] + ".md": md})
	state := &pageState{slug: slugs[0], published: map[string]bool{}}
	for _, s := range slugs {
		state.published[s] = true
	}
	p, err := renderPage(newMarkdown(), docsDir, state)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRenderPage_table_sitsInItsOwnScrollBox(t *testing.T) {
	p := render(
		t,
		"agents",
		"# Agents\n\nIntro.\n\n| Agent | Settings file |\n| --- | --- |\n| Codex | `~/.codex/config.toml` |\n",
	)

	body := string(p.Body)
	open := strings.Index(body, `<div class="table-scroll" tabindex="0"><table>`)
	end := strings.Index(body, "</table></div>")
	if open < 0 || end < open {
		t.Errorf("table isn't wrapped in a scroll box:\n%s", body)
	}
}

func TestRenderPage_codeBlock_getsACopyButtonUnlessItIsOutput(t *testing.T) {
	const button = `<button type="button" class="copy">Copy</button>`
	for name, tc := range map[string]struct {
		info string
		want int
	}{
		"command":                   {info: "bash", want: 1},
		"config":                    {info: "yaml", want: 1},
		"label the lexer lacks":     {info: "no-such-language", want: 1},
		"no label":                  {info: "", want: 0},
		"output kept for its color": {info: "json {.output}", want: 0},
	} {
		t.Run(name, func(t *testing.T) {
			p := render(t, "agents", "# Agents\n\nIntro.\n\n```"+tc.info+"\nmini\n```\n")

			body := string(p.Body)
			if got := strings.Count(body, button); got != tc.want {
				t.Errorf("got %d Copy buttons, want %d:\n%s", got, tc.want, body)
			}
			if strings.Count(body, "<pre") != 1 || strings.Count(body, "</pre>") != 1 {
				t.Errorf("the code should sit in one pre:\n%s", body)
			}
		})
	}
}

func TestRenderPage_links_pointAtSitePagesOrGitHub(t *testing.T) {
	md := "# CLI\n\nSee [config](../configuration.md#cap-long-text), [this](#flags), [internal](../internal/), " +
		"[security](../../SECURITY.md) and [the site](https://example.com).\n"

	p := renderAmong(t, md, []string{"reference/cli", "configuration"})

	for _, want := range []string{
		`href="/docs/configuration/#cap-long-text"`,
		`href="#flags"`,
		`href="https://github.com/getfusi/mini/tree/main/docs/internal"`,
		`href="https://github.com/getfusi/mini/blob/main/SECURITY.md"`,
		`href="https://example.com"`,
	} {
		if !strings.Contains(string(p.Body), want) {
			t.Errorf("body is missing %s:\n%s", want, p.Body)
		}
	}
}

func TestRenderPage_image_loadsFromTheSiteImagesFolder(t *testing.T) {
	md := "# Agents\n\nIntro.\n\n![flow](../images/flow-light.svg#gh-light-mode-only)\n"

	p := render(t, "guides/agents", md)

	if want := `<img src="/images/flow-light.svg#gh-light-mode-only" alt="flow">`; !strings.Contains(
		string(p.Body),
		want,
	) {
		t.Errorf("body is missing %s:\n%s", want, p.Body)
	}
}

func TestRenderPage_imageOutsideDocsImages_failsTheBuild(t *testing.T) {
	docsDir := writeFiles(t, map[string]string{"agents.md": "# Agents\n\nIntro.\n\n![logo](../site/og.png)\n"})

	_, err := renderPage(newMarkdown(), docsDir, &pageState{slug: "agents"})

	if err == nil || !strings.Contains(err.Error(), "isn't in docs/images/") {
		t.Errorf("renderPage = %v, want an error naming the image outside docs/images/", err)
	}
}

func TestRenderPage_githubAlert_rendersAsATitledCallout(t *testing.T) {
	p := render(t, "agents", "# Agents\n\nIntro.\n\n> [!WARNING]\n> Keep tokens out of shared files.\n")

	want := `<blockquote class="callout callout-warning">` +
		`<p class="callout-title">Warning</p>` + "\n<p>Keep tokens out of shared files.</p>\n</blockquote>"
	if !strings.Contains(string(p.Body), want) {
		t.Errorf("body is missing the callout\n%s\nin:\n%s", want, p.Body)
	}
}

func TestRenderPage_plainQuote_staysAQuote(t *testing.T) {
	p := render(t, "agents", "# Agents\n\nIntro.\n\n> [!NOTE] isn't alone on its line.\n")

	if body := string(p.Body); strings.Contains(body, "callout") || !strings.Contains(body, "<blockquote>") {
		t.Errorf("a quote that isn't an alert should render as a plain quote:\n%s", body)
	}
}

func TestRenderPage_sections_getAnchorLinksAndATableOfContents(t *testing.T) {
	p := render(
		t,
		"agents",
		"# Agents\n\nIntro.\n\n## With `mini init`\n\n### Detail\n\n#### Deeper\n\n## By hand\n\n## By hand\n",
	)

	wantTOC := []heading{
		{ID: "with-mini-init", Text: "With mini init"},
		{ID: "by-hand", Text: "By hand"},
		{ID: "by-hand-1", Text: "By hand"},
	}
	if !reflect.DeepEqual(p.TOC, wantTOC) {
		t.Errorf("TOC = %v, want %v: every ## heading, in order", p.TOC, wantTOC)
	}
	want := `<h2 id="with-mini-init">With <code>mini init</code>` +
		`<a class="anchor" href="#with-mini-init" aria-label="Link to With mini init">#</a></h2>`
	if !strings.Contains(string(p.Body), want) {
		t.Errorf("body is missing %s:\n%s", want, p.Body)
	}
	if body := string(p.Body); !strings.Contains(body, `href="#detail"`) || strings.Contains(body, `href="#deeper"`) {
		t.Errorf("## and ### headings should get anchor links, deeper ones none:\n%s", body)
	}
}

func TestGitHubSlug_matchesGitHubsHeadingIDs(t *testing.T) {
	for heading, want := range map[string]string{
		"Tokens and API keys":    "tokens-and-api-keys",
		"response_ttl and more":  "response_ttl-and-more",
		"What's new? (v0.1)":     "whats-new-v01",
		"Café  au lait":          "café--au-lait",
		"mini init --from agent": "mini-init---from-agent",
	} {
		if got := githubSlug(heading); got != want {
			t.Errorf("githubSlug(%q) = %q, want %q", heading, got, want)
		}
	}
}

func TestRenderPage_description_isTheFirstParagraphCutAtAWord(t *testing.T) {
	long := strings.Repeat("mini trims answers ", 12)
	p := render(t, "agents", "# Agents\n\nEvery agent talks to mini\nthe same way, with `mini connect`.\n\n"+long+"\n")
	if want := "Every agent talks to mini the same way, with mini connect."; p.Description != want {
		t.Errorf("Description = %q, want %q", p.Description, want)
	}

	cut := render(t, "agents", "# Agents\n\n"+long+"\n").Description
	kept, ellipsis := strings.CutSuffix(cut, "…")
	if len([]rune(cut)) > descriptionLimit || !ellipsis || !strings.HasPrefix(long, kept+" ") {
		t.Errorf("Description = %q, want at most %d characters, cut at a word with an ellipsis", cut, descriptionLimit)
	}
}
