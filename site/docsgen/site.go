package main

import (
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
)

type sharedOnly struct{ DocsCurrent bool }

func landingFile(docsDir string) string {
	return filepath.Join(docsDir, "..", "site", "index.html")
}

func writeSiteFiles(docsDir, outDir string, pages []page) error {
	if err := writeLanding(landingFile(docsDir), outDir); err != nil {
		return err
	}
	if err := executeTo(filepath.Join(outDir, "404.html"), notFoundTemplate, sharedOnly{}); err != nil {
		return err
	}
	if err := writeSitemap(outDir, pages); err != nil {
		return err
	}
	robots := "User-agent: *\nAllow: /\n\nSitemap: " + siteURL + "/sitemap.xml\n"
	return os.WriteFile(filepath.Join(outDir, "robots.txt"), []byte(robots), 0o644)
}

func writeLanding(src, outDir string) error {
	body, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	t, err := withPartials("index", string(body))
	if err != nil {
		return fmt.Errorf("%s: %w", src, err)
	}
	return executeTo(filepath.Join(outDir, "index.html"), t, sharedOnly{})
}

type sitemapURL struct {
	Loc string `xml:"loc"`
}

type sitemap struct {
	XMLName xml.Name     `xml:"urlset"`
	XMLNS   string       `xml:"xmlns,attr"`
	URLs    []sitemapURL `xml:"url"`
}

func writeSitemap(outDir string, pages []page) error {
	m := sitemap{XMLNS: "http://www.sitemaps.org/schemas/sitemap/0.9", URLs: []sitemapURL{{Loc: siteURL + "/"}}}
	for _, p := range pages {
		m.URLs = append(m.URLs, sitemapURL{Loc: siteURL + pageURL(p.Slug)})
	}
	out, err := xml.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(outDir, "sitemap.xml"), []byte(xml.Header+string(out)+"\n"), 0o644)
}
