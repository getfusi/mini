package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var testNav = []section{
	{Pages: []string{"README", "logins"}},
	{Title: "Reference", Dir: "reference", Pages: []string{"cli"}},
}

const testLanding = `{{- /* note */ -}}<!doctype html>
<head>{{template "head-assets" .}}</head>
<header class="band">{{template "top-nav" .}}<div class="hero">Fewer tokens.</div></header>
{{template "footer" .}}`

func docsTree(t *testing.T, docs map[string]string) (docsDir string) {
	t.Helper()
	files := map[string]string{
		"internal/webtheme/mini-mark.webp": "RIFF",
		"site/index.html":                  testLanding,
		"docs/README.md":                   "# mini docs\n\nStart with [logins](logins.md#sign-in).\n",
		"docs/logins.md":                   "# Logins\n\nHow mini signs in.\n\n## Sign in\n",
		"docs/reference/cli.md":            "# CLI reference\n\nEvery command. See [logins](../logins.md).\n",
		"docs/internal/daemon.md":          "# For contributors\n",
	}
	for name, body := range docs {
		files["docs/"+name] = body
	}
	return filepath.Join(writeFiles(t, files), "docs")
}

func readOut(t *testing.T, outDir, name string) string {
	t.Helper()
	b, err := os.ReadFile(
		filepath.Join(outDir, name),
	) //fileiolint:allow docsgen is its own module and can't import internal/testutil
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestBuild_sectionPage_isPublishedAndLinked(t *testing.T) {
	outDir := t.TempDir()

	if err := build(docsTree(t, nil), outDir, testNav); err != nil {
		t.Fatal(err)
	}

	cli := readOut(t, outDir, "docs/reference/cli/index.html")
	if !strings.Contains(cli, `<a href="/docs/logins/">logins</a>`) {
		t.Errorf("the section page's ../logins.md link should point at /docs/logins/:\n%s", cli)
	}
	if _, err := os.Stat(filepath.Join(outDir, "docs", "internal")); err == nil {
		t.Error("docs/internal/ was published; it should stay on GitHub")
	}
}

func TestBuild_fileMissingFromTheNav_failsTheBuild(t *testing.T) {
	for _, name := range []string{"privacy.md", "reference/flags.md", "guides/setup.md"} {
		docsDir := docsTree(t, map[string]string{name: "# Unlisted\n\nText.\n"})

		err := build(docsDir, t.TempDir(), testNav)

		if err == nil || !strings.Contains(err.Error(), "isn't in docsgen's nav") {
			t.Errorf("%s: build = %v, want an error asking to add it to the nav", name, err)
		}
	}
}

func TestBuild_brokenLink_failsTheBuildNamingIt(t *testing.T) {
	for md, want := range map[string]string{
		"See [gone](gone.md).":                     "links to docs/gone.md, which doesn't exist",
		"See [logins](logins.md#no-such-heading).": "links to #no-such-heading, which isn't a heading in docs/logins.md",
		"See [below](#nowhere).":                   "links to #nowhere, which isn't a heading in docs/README.md",
		"See [security](../SECURITY.md).":          "links to SECURITY.md, which doesn't exist",
	} {
		docsDir := docsTree(t, map[string]string{"README.md": "# mini docs\n\n" + md + "\n"})

		err := build(docsDir, t.TempDir(), testNav)

		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: build = %v, want an error containing %q", md, err, want)
		}
	}
}

func TestBuild_homePage_getsTheSharedHeaderAndFooter(t *testing.T) {
	outDir := t.TempDir()

	if err := build(docsTree(t, nil), outDir, testNav); err != nil {
		t.Fatal(err)
	}

	home := readOut(t, outDir, "index.html")
	for _, want := range []string{"<!doctype html>", `<link rel="stylesheet" href="/style.css">`, `<a href="/docs/">Docs</a>`, `<footer class="footer">`, `<img class="mark" src="data:image/webp;base64,`} {
		if !strings.Contains(home, want) {
			t.Errorf("home page is missing %s:\n%s", want, home)
		}
	}
	if !strings.HasPrefix(home, "<!doctype html>") || strings.Contains(home, "{{") {
		t.Errorf("home page should start with its doctype and hold no template syntax:\n%s", home)
	}
}

func TestBuild_siteFiles_coverEveryPage(t *testing.T) {
	outDir := t.TempDir()

	if err := build(docsTree(t, nil), outDir, testNav); err != nil {
		t.Fatal(err)
	}

	sitemap := readOut(t, outDir, "sitemap.xml")
	for _, url := range []string{"https://mini.getfusi.com/", "https://mini.getfusi.com/docs/", "https://mini.getfusi.com/docs/logins/", "https://mini.getfusi.com/docs/reference/cli/"} {
		if !strings.Contains(sitemap, "<loc>"+url+"</loc>") {
			t.Errorf("sitemap.xml is missing %s:\n%s", url, sitemap)
		}
	}
	if robots := readOut(
		t,
		outDir,
		"robots.txt",
	); !strings.Contains(
		robots,
		"Sitemap: https://mini.getfusi.com/sitemap.xml",
	) {
		t.Errorf("robots.txt doesn't point at the sitemap:\n%s", robots)
	}
	notFound := readOut(t, outDir, "404.html")
	if !strings.Contains(notFound, "Page not found") || !strings.Contains(notFound, `href="/style.css"`) {
		t.Errorf(
			"404.html should say the page wasn't found and load styles from the root, as it's served at any depth:\n%s",
			notFound,
		)
	}
}
