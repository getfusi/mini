package main

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
)

type section struct {
	Title string
	Dir   string // empty means docs/ itself
	Pages []string
}

// The sidebar follows this order. A Markdown file in docs/ or one of its folders that isn't listed fails
// the build rather than going unpublished.
var nav = []section{
	{Pages: []string{"README", "getting-started", "agents", "configuration", "logins", "troubleshooting", "privacy"}},
	{Title: "Reference", Dir: "reference", Pages: []string{"cli"}},
}

// generatedFrom names the code a generated page is made from, which is what an edit should change.
var generatedFrom = map[string]string{"reference/cli": "cmd/mini"}

// docs/internal/ is for contributors and stays on GitHub; build.sh copies docs/images/ as it is.
var unrenderedDirs = []string{"internal", "images"}

func (s section) slug(name string) string {
	if s.Dir == "" {
		return name
	}
	return s.Dir + "/" + name
}

func listedSlugs(sections []section) []string {
	var slugs []string
	for _, s := range sections {
		for _, name := range s.Pages {
			slugs = append(slugs, s.slug(name))
		}
	}
	return slugs
}

func checkEveryFileIsListed(docsDir string, sections []section) error {
	listed := listedSlugs(sections)
	return filepath.WalkDir(docsDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(docsDir, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() && slices.Contains(unrenderedDirs, rel) {
			return filepath.SkipDir
		}
		if d.IsDir() || filepath.Ext(path) != ".md" {
			return nil
		}
		if strings.Count(rel, "/") > 1 {
			return fmt.Errorf("%s is two folders deep; the docs have one level of sections", path)
		}
		if !slices.Contains(listed, strings.TrimSuffix(rel, ".md")) {
			return fmt.Errorf("%s isn't in docsgen's nav (site/docsgen/nav.go); add it there to publish it", path)
		}
		return nil
	})
}

// pageURL is where a page lives on the site: docs/reference/cli.md at /docs/reference/cli/, and a
// folder's README at the folder.
func pageURL(slug string) string {
	return strings.TrimSuffix("/docs/"+slug+"/", "README/")
}
