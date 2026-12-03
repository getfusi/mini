package main

import (
	"fmt"
	"path"
	"strings"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
)

const repoDocs = "https://github.com/getfusi/mini/blob/main/"

type linkRef struct {
	from     string
	repoPath string
	page     string
	fragment string
}

// The docs link to each other as files (configuration.md#…) so they also read well on GitHub.
// On the site a page lives at pageURL(slug), and anything that isn't a public page, such as
// docs/internal/ or SECURITY.md, opens on GitHub.
type linkRewriter struct{}

func (linkRewriter) Transform(doc *ast.Document, _ text.Reader, pc parser.Context) {
	state := stateOf(pc)
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n := n.(type) {
		case *ast.Link:
			n.Destination = []byte(state.linkURL(string(n.Destination)))
		case *ast.Image:
			n.Destination = []byte(state.imageURL(string(n.Destination)))
		}
		return ast.WalkContinue, nil
	})
}

func isExternal(dest string) bool {
	return dest == "" || strings.HasPrefix(dest, "/") || strings.Contains(dest, ":")
}

func (s *pageState) repoPathOf(dest string) (repoPath, fragment string) {
	target, fragment, _ := strings.Cut(dest, "#")
	return path.Clean(path.Join("docs", path.Dir(s.slug), target)), fragment
}

func (s *pageState) linkURL(dest string) string {
	if fragment, ok := strings.CutPrefix(dest, "#"); ok {
		s.links = append(s.links, linkRef{from: s.slug, page: s.slug, fragment: fragment})
		return dest
	}
	if isExternal(dest) {
		return dest
	}
	repoPath, fragment := s.repoPathOf(dest)
	ref := linkRef{from: s.slug, repoPath: repoPath, fragment: fragment}
	if slug, ok := strings.CutSuffix(strings.TrimPrefix(repoPath, "docs/"), ".md"); ok && s.published[slug] {
		ref.page = slug
	}
	s.links = append(s.links, ref)
	if fragment != "" {
		fragment = "#" + fragment
	}
	switch {
	case ref.page != "":
		return pageURL(ref.page) + fragment
	case strings.HasSuffix(strings.TrimSuffix(dest, fragment), "/"):
		return strings.Replace(repoDocs, "/blob/", "/tree/", 1) + repoPath + fragment
	}
	return repoDocs + repoPath + fragment
}

func (s *pageState) imageURL(dest string) string {
	if isExternal(dest) {
		return dest
	}
	repoPath, fragment := s.repoPathOf(dest)
	s.links = append(s.links, linkRef{from: s.slug, repoPath: repoPath})
	image, ok := strings.CutPrefix(repoPath, "docs/images/")
	if !ok {
		s.errs = append(
			s.errs,
			fmt.Errorf("docs/%s.md: image %s isn't in docs/images/, the only images the site publishes", s.slug, dest),
		)
		return dest
	}
	if fragment != "" {
		fragment = "#" + fragment
	}
	return "/images/" + image + fragment
}
