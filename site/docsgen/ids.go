package main

import (
	"strconv"
	"strings"
	"unicode"

	"github.com/yuin/goldmark/ast"
)

// githubIDs gives headings the ids GitHub gives them, so a link like logins.md#tokens-and-api-keys
// lands on the same heading on GitHub and on the site. goldmark's own ids differ: they turn _ into -
// and drop letters outside ASCII.
type githubIDs struct {
	used map[string]bool
}

func newGitHubIDs() *githubIDs { return &githubIDs{used: map[string]bool{}} }

func (g *githubIDs) Generate(value []byte, _ ast.NodeKind) []byte {
	base := githubSlug(string(value))
	id := base
	for n := 1; g.used[id]; n++ {
		id = base + "-" + strconv.Itoa(n)
	}
	g.used[id] = true
	return []byte(id)
}

func (g *githubIDs) Put(value []byte) { g.used[string(value)] = true }

func githubSlug(heading string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(heading)) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) || r == '-' || r == '_':
			b.WriteRune(r)
		case r == ' ':
			b.WriteByte('-')
		}
	}
	return b.String()
}
