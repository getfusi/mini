//go:build test

package configui

import (
	"bytes"
	"io"
	"io/fs"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/webtheme"
)

func TestPage_servesEveryAssetWithItsSecurityHeaders(t *testing.T) {
	p := newPage(t)
	p.open("svc")
	for _, path := range pagePaths(t) {
		resp := get(t, p.base+path)

		if resp.StatusCode != http.StatusOK || !hasSecurityHeaders(resp.Header) {
			t.Errorf("GET %s = %d, headers %v; want it with the security headers", path, resp.StatusCode, resp.Header)
		}
	}
}

func TestPage_servesEveryFileTheIndexLinks(t *testing.T) {
	p := newPage(t)
	p.open("svc")
	links := regexp.MustCompile(`(?:src|href)="([^"]+)"`).FindAllSubmatch(indexPage, -1)
	for _, link := range links {
		if resp := get(t, p.base+"/"+string(link[1])); resp.StatusCode != http.StatusOK {
			t.Errorf(
				"index.html links %s, which is %d; want it served (names are fixed in web/vite.config.ts)",
				link[1],
				resp.StatusCode,
			)
		}
	}
}

func TestPage_aDirectoryIsNotFoundWithTheSecurityHeadersAndNoListing(t *testing.T) {
	p := newPage(t)
	p.open("svc")
	for _, path := range []string{"/theme/", "/theme", "/theme//"} {
		resp, err := http.Get(p.base + path)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}

		if resp.StatusCode != http.StatusNotFound || !hasSecurityHeaders(resp.Header) ||
			bytes.Contains(body, []byte(".js")) {
			t.Errorf("GET %s = %d, headers %v, body %q; want not found with the security headers and no listing",
				path, resp.StatusCode, resp.Header, body)
		}
	}
}

func TestPage_makesTheBrowserRecheckThePageAndAssetsOnEveryLoad(t *testing.T) {
	p := newPage(t)
	p.open("svc")
	for _, path := range pagePaths(t) {
		if got := get(t, p.base+path).Header.Get("Cache-Control"); got != "no-cache" {
			t.Errorf("GET %s Cache-Control = %q, want no-cache", path, got)
		}
	}
	if got := get(t, p.base+"/api/server").Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("GET /api/server Cache-Control = %q, want no-store", got)
	}
}

func pagePaths(t *testing.T) []string {
	t.Helper()
	paths := []string{"/"}
	builtFiles, err := fs.Glob(distFiles, "dist/*")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range builtFiles {
		paths = append(paths, strings.TrimPrefix(name, "dist"))
	}
	themeFiles, err := fs.Glob(webtheme.Files, "*")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range themeFiles {
		paths = append(paths, "/theme/"+name)
	}
	return paths
}

func get(t *testing.T, url string) *http.Response {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp
}

func hasSecurityHeaders(h http.Header) bool {
	return h.Get("Content-Security-Policy") == contentSecurityPolicy &&
		h.Get("X-Content-Type-Options") == "nosniff" && h.Get("Referrer-Policy") == "no-referrer"
}

func TestPage_servesEveryThemeFileTheBundleUses(t *testing.T) {
	p := newPage(t)
	p.open("svc")
	bundle, err := distFiles.ReadFile("dist/app.js")
	if err != nil {
		t.Fatal(err)
	}
	links := regexp.MustCompile("[\"`'](theme/[\\w.-]+)[\"`']").FindAllSubmatch(bundle, -1)
	if len(links) == 0 {
		t.Fatal("dist/app.js names no theme/ file; want at least the fusi logo of the sign-in credit")
	}
	for _, link := range links {
		if resp := get(t, p.base+"/"+string(link[1])); resp.StatusCode != http.StatusOK {
			t.Errorf(
				"dist/app.js uses %s, which is %d; want it served from internal/webtheme",
				link[1],
				resp.StatusCode,
			)
		}
	}
}
