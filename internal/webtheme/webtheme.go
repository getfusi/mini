// Package webtheme is the look of mini's browser pages. A page serves Files under /theme/
// and links palette.css and theme.css, which loads the font beside it, so the pages work offline
// under a self-only Content-Security-Policy. A page that can't serve files embeds InlineCSS instead.
//
// The sign-in screen, which the login callback's page and the config page both show, takes its marks
// and shared words from sign_in.json and fits its name with fit_name.js. The config page's bundle
// imports both, so after changing either, rebuild it with npm run --prefix web build.
//
// archivo.woff2 is the Archivo variable font (Latin subset, widths 100–125%), under the SIL Open
// Font License in ARCHIVO-OFL.txt. fusi-icon.webp is the logo of fusi, the team that makes mini.
package webtheme

import (
	"embed"
	"encoding/base64"
	"encoding/json"
	"strings"
	"sync"
)

//go:embed palette.css theme.css archivo.woff2 ARCHIVO-OFL.txt mini-mark.webp mini-icon.png fusi-icon.webp
var Files embed.FS

// FitNameModule is fit_name.js, an ES module exporting keepNameFitted(name).
//
//go:embed fit_name.js
var FitNameModule string

//go:embed sign_in.json
var signInJSON []byte

const fontURL = `url("archivo.woff2")`

// PaletteCSS is the colour and font tokens alone, light and dark, for a page too brief to load the theme.
var PaletteCSS = sync.OnceValue(func() string { return mustRead("palette.css") })

// InlineCSS is the palette and theme with the font as a data URL, for a page whose server may be gone
// before the browser fetches anything else, such as the login callback's.
var InlineCSS = sync.OnceValue(func() string {
	css := PaletteCSS() + mustRead("theme.css")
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

// FusiIconDataURI is the fusi logo of the login callback page's credit as a data URL, since that page's
// server may be gone before the browser fetches anything else.
var FusiIconDataURI = sync.OnceValue(func() string {
	return "data:image/webp;base64," + base64.StdEncoding.EncodeToString([]byte(mustRead("fusi-icon.webp")))
})

// SignIn is sign_in.json: the status marks' path data by tone (success, danger, neutral), and the
// words both pages use. Connected.Message names the server where it says {name}.
type SignIn struct {
	ViewBox string            `json:"viewBox"`
	Marks   map[string]string `json:"marks"`
	Labels  struct {
		Connected string `json:"connected"`
		Failed    string `json:"failed"`
	} `json:"labels"`
	Connected struct {
		Message string `json:"message"`
		Hint    string `json:"hint"`
	} `json:"connected"`
}

var SignInScreen = sync.OnceValue(func() SignIn {
	var s SignIn
	if err := json.Unmarshal(signInJSON, &s); err != nil {
		panic(err)
	}
	return s
})

func mustRead(name string) string {
	data, err := Files.ReadFile(name)
	if err != nil {
		panic(err) // the embedded files are fixed at build time
	}
	return string(data)
}
