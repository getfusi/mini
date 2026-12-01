package authtest

import (
	"html"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// LaunchedURL returns the URL a browser launcher file sends the browser to, given the file://
// target the browser was opened with.
func LaunchedURL(t *testing.T, target string) string {
	t.Helper()
	u, err := url.Parse(target)
	if err != nil || u.Scheme != "file" {
		t.Fatalf("browser target = %q, want a file:// launcher", target)
	}
	page, err := os.ReadFile(filepath.FromSlash(u.Path)) //fileiolint:allow reading a launcher the code under test wrote
	if err != nil {
		t.Fatalf("read launcher: %v", err)
	}
	_, rest, found := strings.Cut(string(page), `content="0;url=`)
	escaped, _, closed := strings.Cut(rest, `"`)
	if !found || !closed {
		t.Fatalf("launcher has no refresh URL: %s", page)
	}
	return html.UnescapeString(escaped)
}
