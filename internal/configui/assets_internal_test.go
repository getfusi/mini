//go:build test

package configui

import (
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

func TestPage_makesTheBrowserRecheckThePageAndAssetsOnEveryLoad(t *testing.T) {
	p := newPage(t)
	p.open("svc")
	for _, path := range pagePaths(t) {
		if got := get(t, p.base+path).Header.Get("Cache-Control"); got != "no-cache" {
			t.Errorf("GET %s Cache-Control = %q, want no-cache", path, got)
		}
	}
	if got := get(t, p.base+"/api/servers").Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("GET /api/servers Cache-Control = %q, want no-store", got)
	}
}

func pagePaths(t *testing.T) []string {
	t.Helper()
	paths := []string{"/"}
	eachAsset(t, func(path string, _ []byte) { paths = append(paths, strings.TrimPrefix(path, "assets")) })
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

// Upstream descriptions and schemas are untrusted, so the page may only ever insert them as text.
func TestAssets_neverInsertHTML(t *testing.T) {
	insertsHTML := regexp.MustCompile(`innerHTML|dangerouslySetInnerHTML`)
	eachAsset(t, func(path string, data []byte) {
		if !strings.HasPrefix(path, "assets/vendor/") && insertsHTML.Match(data) {
			t.Errorf("%s inserts HTML", path)
		}
	})
}

func eachAsset(t *testing.T, visit func(path string, data []byte)) {
	t.Helper()
	err := fs.WalkDir(assetFiles, "assets", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := assetFiles.ReadFile(path)
		visit(path, data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}
