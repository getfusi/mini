package main

import (
	"fmt"
	"html"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
)

type heading struct {
	ID   string
	Text string
}

type headingAnchors struct{}

func (headingAnchors) Transform(doc *ast.Document, reader text.Reader, pc parser.Context) {
	state := stateOf(pc)
	src := reader.Source()
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		h, ok := n.(*ast.Heading)
		if !ok || !entering || h.Level < 2 || h.Level > 3 {
			return ast.WalkContinue, nil
		}
		id, ok := h.AttributeString("id")
		if !ok {
			return ast.WalkSkipChildren, nil
		}
		title := plainText(h, src)
		if h.Level == 2 {
			state.toc = append(state.toc, heading{ID: string(id.([]byte)), Text: title})
		}
		h.AppendChild(h, anchorLink(string(id.([]byte)), title))
		return ast.WalkSkipChildren, nil
	})
}

func anchorLink(id, title string) ast.Node {
	// Written as HTML because goldmark drops the aria-label a screen reader needs from a link node's attributes.
	link := ast.NewString(fmt.Appendf(nil,
		`<a class="anchor" href="#%s" aria-label="Link to %s">#</a>`, id, html.EscapeString(title)))
	link.SetCode(true)
	return link
}
