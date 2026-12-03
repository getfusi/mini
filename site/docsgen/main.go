// docsgen renders the public docs (docs/*.md and their sections) into mini.getfusi.com/docs/ at build
// time, so the site serves plain HTML with no script. It also gives the home page its shared header
// and footer, and writes the 404 page, sitemap.xml and robots.txt. It is its own module so mini's
// binary doesn't carry a Markdown renderer.
//
//	go run ./site/docsgen DOCS_DIR OUT_DIR
package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: docsgen DOCS_DIR OUT_DIR")
		os.Exit(2)
	}
	if err := run(os.Args[1], os.Args[2]); err != nil {
		fmt.Fprintln(os.Stderr, "docsgen:", err)
		os.Exit(1)
	}
}

func run(docsDir, outDir string) error { return build(docsDir, outDir, nav) }

func build(docsDir, outDir string, sections []section) error {
	docsDir = filepath.Clean(docsDir)
	if err := checkEveryFileIsListed(docsDir, sections); err != nil {
		return err
	}
	pages, err := renderPages(docsDir, sections)
	if err != nil {
		return err
	}
	if err := checkLinks(filepath.Dir(docsDir), pages); err != nil {
		return err
	}
	for _, p := range pages {
		if err := writePage(outDir, p, pages); err != nil {
			return err
		}
	}
	if err := writeSiteFiles(docsDir, outDir, pages); err != nil {
		return err
	}
	return embedHeaderMark(outDir, markFile(docsDir))
}

func renderPages(docsDir string, sections []section) ([]page, error) {
	published := map[string]bool{}
	for _, slug := range listedSlugs(sections) {
		published[slug] = true
	}
	md := newMarkdown()
	var pages []page
	var errs []error
	for _, s := range sections {
		for _, name := range s.Pages {
			p, err := renderPage(md, docsDir, &pageState{slug: s.slug(name), published: published})
			p.Section = s.Title
			pages = append(pages, p)
			errs = append(errs, err)
		}
	}
	return pages, errors.Join(errs...)
}

func checkLinks(repoRoot string, pages []page) error {
	ids := map[string]map[string]bool{}
	for _, p := range pages {
		ids[p.Slug] = p.ids
	}
	var errs []error
	for _, p := range pages {
		for _, l := range p.links {
			errs = append(errs, checkLink(repoRoot, l, ids))
		}
	}
	return errors.Join(errs...)
}

func checkLink(repoRoot string, l linkRef, ids map[string]map[string]bool) error {
	if l.repoPath != "" {
		if _, err := os.Stat(filepath.Join(repoRoot, filepath.FromSlash(l.repoPath))); err != nil {
			return fmt.Errorf("docs/%s.md links to %s, which doesn't exist", l.from, l.repoPath)
		}
	}
	if l.page != "" && l.fragment != "" && !ids[l.page][l.fragment] {
		return fmt.Errorf("docs/%s.md links to #%s, which isn't a heading in docs/%s.md", l.from, l.fragment, l.page)
	}
	return nil
}

func writePage(outDir string, p page, pages []page) error {
	dir := filepath.Join(outDir, filepath.FromSlash(pageURL(p.Slug)))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return executeTo(filepath.Join(dir, "index.html"), docTemplate, layoutData{Page: p, Pages: pages})
}
