package main

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var testMark = []byte("RIFF-not-really-webp")

func writeSite(t *testing.T, pages map[string]string) (outDir, markPath string) {
	t.Helper()
	outDir, markPath = t.TempDir(), filepath.Join(t.TempDir(), "mini-mark.webp")
	if err := os.WriteFile(
		markPath,
		testMark,
		0o644,
	); err != nil { //fileiolint:allow docsgen is its own module and can't import internal/testutil
		t.Fatal(err)
	}
	for name, body := range pages {
		path := filepath.Join(outDir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(
			path,
			[]byte(body),
			0o644,
		); err != nil { //fileiolint:allow docsgen is its own module and can't import internal/testutil
			t.Fatal(err)
		}
	}
	return outDir, markPath
}

func TestEmbedHeaderMark_everyPage_getsTheMarkAsADataURI(t *testing.T) {
	outDir, markPath := writeSite(t, map[string]string{
		"index.html":             `<a><img class="mark" src="mini-mark.webp" alt="" width="33" height="22"></a>`,
		"docs/logins/index.html": `<a><img class="mark" src="/mini-mark.webp" alt="" width="33" height="22"></a>`,
		"docs/other.html":        `<p>no header</p>`,
	})

	if err := embedHeaderMark(outDir, markPath); err != nil {
		t.Fatal(err)
	}

	want := `<img class="mark" src="data:image/webp;base64,` + base64.StdEncoding.EncodeToString(testMark) + `"`
	for _, name := range []string{"index.html", "docs/logins/index.html"} {
		page, err := os.ReadFile(
			filepath.Join(outDir, name),
		) //fileiolint:allow docsgen is its own module and can't import internal/testutil
		if err != nil {
			t.Fatal(err)
		}
		if got := string(page); !strings.Contains(got, want) || strings.Contains(got, "mini-mark.webp") {
			t.Errorf("%s = %q, want the mark embedded as a data URI", name, got)
		}
	}
}

func TestEmbedHeaderMark_aMarkFromAnotherFile_failsTheBuild(t *testing.T) {
	outDir, markPath := writeSite(t, map[string]string{
		"index.html": `<img class="mark" src="/images/mark.png" alt="" width="33" height="22">`,
	})

	if err := embedHeaderMark(outDir, markPath); err == nil || !strings.Contains(err.Error(), "loads from a file") {
		t.Errorf("embedHeaderMark = %v, want an error naming the page that loads the mark from a file", err)
	}
}
