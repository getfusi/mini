package main

import (
	"bytes"
	"errors"
	"fmt"
	"html/template"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	chromahtml "github.com/alecthomas/chroma/v2/formatters/html"
	"github.com/yuin/goldmark"
	highlighting "github.com/yuin/goldmark-highlighting/v2"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

type page struct {
	Slug        string
	Section     string
	Title       string
	Description string
	Body        template.HTML
	TOC         []heading
	ids         map[string]bool
	links       []linkRef
}

type pageState struct {
	slug      string
	published map[string]bool
	links     []linkRef
	toc       []heading
	errs      []error
}

var pageStateKey = parser.NewContextKey()

func stateOf(pc parser.Context) *pageState {
	state, _ := pc.Get(pageStateKey).(*pageState)
	return state
}

const descriptionLimit = 160 // about what a search result or link preview shows

func newMarkdown() goldmark.Markdown {
	return goldmark.New(
		goldmark.WithExtensions(
			extension.GFM,
			highlighting.NewHighlighting(
				highlighting.WithFormatOptions(chromahtml.WithClasses(true)),
				highlighting.WithWrapperRenderer(renderCodeBlock),
			),
		),
		goldmark.WithParserOptions(
			parser.WithAutoHeadingID(),
			parser.WithASTTransformers(
				util.Prioritized(linkRewriter{}, 100),
				util.Prioritized(githubAlerts{}, 200),
				util.Prioritized(headingAnchors{}, 300),
			),
		),
	)
}

func renderPage(md goldmark.Markdown, docsDir string, state *pageState) (page, error) {
	path := filepath.Join(docsDir, filepath.FromSlash(state.slug)+".md")
	src, err := os.ReadFile(path)
	if err != nil {
		return page{}, err
	}
	ids := newGitHubIDs()
	pc := parser.NewContext(parser.WithIDs(ids))
	pc.Set(pageStateKey, state)
	doc := md.Parser().Parse(text.NewReader(src), parser.WithContext(pc))
	var body bytes.Buffer
	if err := md.Renderer().Render(&body, src, doc); err != nil {
		return page{}, fmt.Errorf("render %s: %w", path, err)
	}
	p := page{
		Slug:  state.slug,
		Body:  template.HTML(scrollTables(body.String())),
		TOC:   state.toc,
		ids:   ids.used,
		links: state.links,
	} //nolint:gosec // The renderer escapes text and drops raw HTML; anchorLink escapes the heading it writes.
	p.Title, p.Description = firstHeading(doc, src), description(doc, src)
	return p, describedPage(path, p, state.errs)
}

func describedPage(path string, p page, errs []error) error {
	if p.Title == "" {
		errs = append(errs, fmt.Errorf("%s has no # heading to title the page", path))
	}
	if p.Description == "" {
		errs = append(errs, fmt.Errorf("%s has no paragraph under its heading to describe the page", path))
	}
	return errors.Join(errs...)
}

func firstHeading(doc ast.Node, src []byte) string {
	for n := doc.FirstChild(); n != nil; n = n.NextSibling() {
		if h, ok := n.(*ast.Heading); ok && h.Level == 1 {
			return plainText(h, src)
		}
	}
	return ""
}

func description(doc ast.Node, src []byte) string {
	for n := doc.FirstChild(); n != nil; n = n.NextSibling() {
		if p, ok := n.(*ast.Paragraph); ok {
			return shorten(strings.Join(strings.Fields(plainText(p, src)), " "), descriptionLimit)
		}
	}
	return ""
}

func shorten(s string, limit int) string {
	if utf8.RuneCountInString(s) <= limit {
		return s
	}
	cut := string([]rune(s)[:limit-1])
	if i := strings.LastIndexByte(cut, ' '); i > 0 {
		cut = cut[:i]
	}
	return strings.TrimRight(cut, " ,.;:") + "…"
}

func plainText(n ast.Node, src []byte) string {
	var b strings.Builder
	_ = ast.Walk(n, func(c ast.Node, entering bool) (ast.WalkStatus, error) {
		if t, ok := c.(*ast.Text); ok && entering {
			b.Write(t.Segment.Value(src))
			if t.SoftLineBreak() {
				b.WriteByte(' ')
			}
		}
		return ast.WalkContinue, nil
	})
	return b.String()
}

// scrollTables puts each table in its own sideways scroll box, so a table too wide for a phone
// scrolls by itself instead of the whole page. The box takes focus so it can scroll by keyboard.
func scrollTables(html string) string {
	html = strings.ReplaceAll(html, "<table>", `<div class="table-scroll" tabindex="0"><table>`)
	return strings.ReplaceAll(html, "</table>", "</table></div>")
}
