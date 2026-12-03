package main

import (
	"encoding/base64"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// The header mark is embedded as a data URI so it paints with the page's first frame: as a file it
// was fetched and decoded after first paint, and the white tile flashed empty on every docs
// navigation.
var headerMarkSrc = regexp.MustCompile(`(<img class="mark" src=")/?mini-mark\.webp"`)

const markImg = `<img class="mark" src="`

// markFile is the one header mark the binary's pages also embed.
func markFile(docsDir string) string {
	return filepath.Join(docsDir, "..", "internal", "webtheme", "mini-mark.webp")
}

// embedHeaderMark points every page's header mark under outDir at a data URI, and fails if any
// page still loads it from a file.
func embedHeaderMark(outDir, markPath string) error {
	mark, err := os.ReadFile(markPath)
	if err != nil {
		return err
	}
	uri := "data:image/webp;base64," + base64.StdEncoding.EncodeToString(mark)
	return filepath.WalkDir(outDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(path) != ".html" {
			return err
		}
		return embedInPage(path, uri)
	})
}

func embedInPage(path, uri string) error {
	page, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	embedded := headerMarkSrc.ReplaceAllString(string(page), `${1}`+strings.ReplaceAll(uri, "$", "$$")+`"`)
	if strings.Count(embedded, markImg) != strings.Count(embedded, markImg+"data:") {
		return fmt.Errorf("%s: the header mark loads from a file; embed it as a data URI", path)
	}
	return os.WriteFile(path, []byte(embedded), 0o644)
}
