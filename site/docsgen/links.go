package main

import (
	"path"
	"strings"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
)

const repoDocs = "https://github.com/getfusi/mini/blob/main/"

// The docs link to each other as files (configuration.md#…) so they also read well on GitHub.
// On the site a page lives at /docs/SLUG/, and anything that isn't a public page, such as
// docs/internal/ or SECURITY.md, opens on GitHub.
type linkRewriter struct{}

func (linkRewriter) Transform(doc *ast.Document, _ text.Reader, _ parser.Context) {
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if link, ok := n.(*ast.Link); ok && entering {
			link.Destination = []byte(siteURL(string(link.Destination)))
		}
		return ast.WalkContinue, nil
	})
}

func siteURL(dest string) string {
	if dest == "" || strings.HasPrefix(dest, "#") || strings.HasPrefix(dest, "/") || strings.Contains(dest, "://") {
		return dest
	}
	target, fragment, _ := strings.Cut(dest, "#")
	if fragment != "" {
		fragment = "#" + fragment
	}
	if slug, ok := strings.CutSuffix(target, ".md"); ok && !strings.Contains(slug, "/") {
		if slug == "README" {
			return "/docs/" + fragment
		}
		return "/docs/" + slug + "/" + fragment
	}
	resolved := path.Clean(path.Join("docs", target))
	if strings.HasSuffix(target, "/") {
		return strings.Replace(repoDocs, "/blob/", "/tree/", 1) + resolved + fragment
	}
	return repoDocs + resolved + fragment
}
