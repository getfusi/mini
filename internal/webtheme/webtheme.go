// Package webtheme is the look of mini's browser pages. A page serves Files under /theme/
// and links theme.css, which loads the font beside it, so the pages work offline under a
// self-only Content-Security-Policy. A page that can't serve files embeds InlineCSS instead.
//
// archivo.woff2 is the Archivo variable font (Latin subset, widths 100–125%), under the SIL Open
// Font License in ARCHIVO-OFL.txt.
package webtheme

import (
	"embed"
	"encoding/base64"
	"strings"
	"sync"
)

//go:embed theme.css archivo.woff2 ARCHIVO-OFL.txt mini-mark.webp mini-icon.png
var Files embed.FS

const fontURL = `url("archivo.woff2")`

// InlineCSS is theme.css with the font as a data URL, for a page whose server may be gone before
// the browser fetches anything else, such as the login callback's.
var InlineCSS = sync.OnceValue(func() string {
	css := mustRead("theme.css")
	font := `url("data:font/woff2;base64,` + base64.StdEncoding.EncodeToString([]byte(mustRead("archivo.woff2"))) + `")`
	return strings.Replace(css, fontURL, font, 1)
})

// MarkDataURI is the header mark as a data URL, so a page paints it with its first frame instead
// of fetching it after.
var MarkDataURI = sync.OnceValue(func() string {
	return "data:image/webp;base64," + base64.StdEncoding.EncodeToString([]byte(mustRead("mini-mark.webp")))
})

// IconDataURI is the tab icon as a data URL, so a page whose server may be gone still shows it, and a
// browser never asks for /favicon.ico.
var IconDataURI = sync.OnceValue(func() string {
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte(mustRead("mini-icon.png")))
})

func mustRead(name string) string {
	data, err := Files.ReadFile(name)
	if err != nil {
		panic(err) // the embedded files are fixed at build time
	}
	return string(data)
}
