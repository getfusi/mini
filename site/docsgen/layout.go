package main

import "html/template"

type layoutData struct {
	Page  page
	Pages []page
}

func (d layoutData) URL(p page) string {
	if p.Slug == "README" {
		return "/docs/"
	}
	return "/docs/" + p.Slug + "/"
}

// Label names a page in the menus and the previous and next links; the README is the docs' overview.
func (d layoutData) Label(p page) string {
	if p.Slug == "README" {
		return "Overview"
	}
	return p.Title
}

func (d layoutData) Prev() *page { return d.neighbor(-1) }

func (d layoutData) Next() *page { return d.neighbor(1) }

func (d layoutData) neighbor(step int) *page {
	for i, p := range d.Pages {
		if p.Slug != d.Page.Slug {
			continue
		}
		if j := i + step; j >= 0 && j < len(d.Pages) {
			return &d.Pages[j]
		}
		return nil
	}
	return nil
}

func (d layoutData) DocTitle() string {
	if d.Page.Slug == "README" {
		return "mini docs"
	}
	return d.Page.Title + " · mini docs"
}

func (d layoutData) SourceURL() string {
	return repoDocs + "docs/" + d.Page.Slug + ".md"
}

var layout = template.Must(template.New("page").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.DocTitle}}</title>
<meta name="color-scheme" content="light dark">
<link rel="icon" href="/favicon.ico" sizes="32x32">
<link rel="icon" href="/favicon-32.png" type="image/png" sizes="32x32">
<link rel="apple-touch-icon" href="/apple-touch-icon.png">
<link rel="preload" href="/fonts/archivo.woff2" as="font" type="font/woff2" crossorigin>
<link rel="stylesheet" href="/style.css">
<link rel="stylesheet" href="/docs.css">
</head>
<body class="docs-page">
<header class="band">
  <nav class="top" aria-label="Main">
    <a class="wordmark" href="/" aria-label="mini home">
      <img class="mark" src="/mini-mark.webp" alt="" width="33" height="22">
      <span>mini</span>
    </a>
    <div class="top-links">
      <a href="/docs/"{{if eq .Page.Slug "README"}} aria-current="page"{{end}}>Docs</a>
      <a href="https://github.com/getfusi/mini">GitHub</a>
    </div>
  </nav>
</header>
<div class="docs">
  <nav class="docs-nav" aria-label="Docs">
    <ul>
{{- range .Pages}}
      <li><a href="{{$.URL .}}"{{if eq .Slug $.Page.Slug}} aria-current="page"{{end}}>{{$.Label .}}</a></li>
{{- end}}
    </ul>
  </nav>
  <details class="docs-menu">
    <summary><span class="docs-menu-kicker">Docs</span> {{.Label .Page}}</summary>
    <nav aria-label="Docs">
      <ul>
{{- range .Pages}}
        <li><a href="{{$.URL .}}"{{if eq .Slug $.Page.Slug}} aria-current="page"{{end}}>{{$.Label .}}</a></li>
{{- end}}
      </ul>
    </nav>
  </details>
  <main class="prose">
{{.Page.Body}}
    <nav class="docs-pager" aria-label="Previous and next">
{{- with .Prev}}
      <a class="prev" href="{{$.URL .}}" rel="prev"><span>Previous</span> {{$.Label .}}</a>
{{- end}}
{{- with .Next}}
      <a class="next" href="{{$.URL .}}" rel="next"><span>Next</span> {{$.Label .}}</a>
{{- end}}
    </nav>
    <p class="docs-source"><a href="{{.SourceURL}}">Edit this page on GitHub</a></p>
  </main>
</div>
<footer class="footer">
  <p>mini is open source under the <a href="https://github.com/getfusi/mini/blob/main/LICENSE">MIT license</a>. © 2026 The mini authors.</p>
  <p><a class="made-by" href="https://getfusi.com"><img src="/fusi-icon.webp" alt="" width="20" height="20">mini is made by fusi</a></p>
</footer>
</body>
</html>
`))
