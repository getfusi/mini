// docsgen renders the public docs (docs/*.md) into mini.getfusi.com/docs/ at build time, so the
// site serves plain HTML with no script. It is its own module so mini's binary doesn't carry a
// Markdown renderer.
//
//	go run ./site/docsgen DOCS_DIR OUT_DIR
package main

import (
	"bytes"
	"fmt"
	"html/template"
	"os"
	"path/filepath"
	"slices"
	"strings"

	chromahtml "github.com/alecthomas/chroma/v2/formatters/html"
	"github.com/yuin/goldmark"
	highlighting "github.com/yuin/goldmark-highlighting/v2"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// The sidebar follows this order. A Markdown file in docs/ that isn't listed fails the build
// rather than going unpublished.
var order = []string{"README", "getting-started", "agents", "configuration", "logins", "troubleshooting", "privacy"}

type page struct {
	Slug  string
	Title string
	Body  template.HTML
}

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

func run(docsDir, outDir string) error {
	if err := checkEveryFileIsListed(docsDir); err != nil {
		return err
	}
	md := newMarkdown()
	pages := make([]page, 0, len(order))
	for _, slug := range order {
		p, err := renderPage(md, filepath.Join(docsDir, slug+".md"), slug)
		if err != nil {
			return err
		}
		pages = append(pages, p)
	}
	for _, p := range pages {
		if err := writePage(outDir, p, pages); err != nil {
			return err
		}
	}
	return embedHeaderMark(outDir, markFile(docsDir))
}

func checkEveryFileIsListed(docsDir string) error {
	files, err := filepath.Glob(filepath.Join(docsDir, "*.md"))
	if err != nil {
		return err
	}
	for _, f := range files {
		if slug := strings.TrimSuffix(filepath.Base(f), ".md"); !slices.Contains(order, slug) {
			return fmt.Errorf("%s isn't in docsgen's page order; add it there to publish it", f)
		}
	}
	return nil
}

func newMarkdown() goldmark.Markdown {
	return goldmark.New(
		goldmark.WithExtensions(
			extension.GFM,
			highlighting.NewHighlighting(highlighting.WithFormatOptions(chromahtml.WithClasses(true))),
		),
		goldmark.WithParserOptions(
			parser.WithAutoHeadingID(),
			parser.WithASTTransformers(util.Prioritized(linkRewriter{}, 100)),
		),
	)
}

func renderPage(md goldmark.Markdown, path, slug string) (page, error) {
	src, err := os.ReadFile(path)
	if err != nil {
		return page{}, err
	}
	doc := md.Parser().Parse(text.NewReader(src))
	var body bytes.Buffer
	if err := md.Renderer().Render(&body, src, doc); err != nil {
		return page{}, fmt.Errorf("render %s: %w", path, err)
	}
	title := firstHeading(doc, src)
	if title == "" {
		return page{}, fmt.Errorf("%s has no # heading to title the page", path)
	}
	// The renderer escapes the Markdown's text and drops raw HTML, so its output is safe to embed.
	return page{Slug: slug, Title: title, Body: template.HTML(scrollTables(body.String()))}, nil //nolint:gosec
}

func firstHeading(doc ast.Node, src []byte) string {
	for n := doc.FirstChild(); n != nil; n = n.NextSibling() {
		if h, ok := n.(*ast.Heading); ok && h.Level == 1 {
			return plainText(h, src)
		}
	}
	return ""
}

func plainText(n ast.Node, src []byte) string {
	var b strings.Builder
	_ = ast.Walk(n, func(c ast.Node, entering bool) (ast.WalkStatus, error) {
		if t, ok := c.(*ast.Text); ok && entering {
			b.Write(t.Segment.Value(src))
		}
		return ast.WalkContinue, nil
	})
	return b.String()
}

func writePage(outDir string, p page, pages []page) error {
	dir := filepath.Join(outDir, "docs")
	if p.Slug != "README" {
		dir = filepath.Join(dir, p.Slug)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	var out bytes.Buffer
	if err := layout.Execute(&out, layoutData{Page: p, Pages: pages}); err != nil {
		return fmt.Errorf("lay out %s: %w", p.Slug, err)
	}
	return os.WriteFile(filepath.Join(dir, "index.html"), out.Bytes(), 0o644)
}

// scrollTables puts each table in its own sideways scroll box, so a table too wide for a phone
// scrolls by itself instead of the whole page. The box takes focus so it can scroll by keyboard.
func scrollTables(html string) string {
	html = strings.ReplaceAll(html, "<table>", `<div class="table-scroll" tabindex="0"><table>`)
	return strings.ReplaceAll(html, "</table>", "</table></div>")
}
