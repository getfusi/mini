package main

var docTemplate = mustWithPartials("page", `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.DocTitle}}</title>
<meta name="description" content="{{.Page.Description}}">
<link rel="canonical" href="{{.CanonicalURL}}">
<meta property="og:type" content="article">
<meta property="og:site_name" content="mini">
<meta property="og:url" content="{{.CanonicalURL}}">
<meta property="og:title" content="{{.DocTitle}}">
<meta property="og:description" content="{{.Page.Description}}">
<meta property="og:image" content="`+siteURL+`/og.png">
<meta property="og:image:width" content="1200">
<meta property="og:image:height" content="630">
<meta property="og:image:alt" content="mini: fewer tokens, more control">
<meta name="twitter:card" content="summary_large_image">
{{template "head-assets" .}}
<link rel="stylesheet" href="/docs.css">
</head>
<body class="docs-page">
<header class="band">
  {{template "top-nav" .}}
</header>
<div class="docs{{if .HasTOC}} has-toc{{end}}">
  <nav class="docs-nav" aria-label="Docs">
{{- template "nav-groups" .}}
  </nav>
  <details class="docs-menu">
    <summary><span class="docs-menu-kicker">Docs</span> {{.Label .Page}}</summary>
    <nav aria-label="Docs">
{{- template "nav-groups" .}}
    </nav>
  </details>
  <main class="prose">
{{.Heading}}
{{- if .HasTOC}}
    <details class="toc-menu">
      <summary>On this page</summary>
      {{template "toc" .}}
    </details>
{{- end}}
{{.Content}}
    <nav class="docs-pager" aria-label="Previous and next">
{{- with .Prev}}
      <a class="prev" href="{{pageURL .Slug}}" rel="prev"><span>Previous</span> {{$.Label .}}</a>
{{- end}}
{{- with .Next}}
      <a class="next" href="{{pageURL .Slug}}" rel="next"><span>Next</span> {{$.Label .}}</a>
{{- end}}
    </nav>
    <p class="docs-source"><a href="{{.SourceURL}}">{{.SourceLabel}}</a></p>
  </main>
{{- if .HasTOC}}
  <nav class="docs-toc" aria-labelledby="toc-title">
    <p id="toc-title" class="docs-toc-title">On this page</p>
    {{template "toc" .}}
  </nav>
{{- end}}
</div>
{{template "footer" .}}
{{template "copy-script"}}
</body>
</html>
{{define "nav-groups"}}
{{- range .Groups}}
{{- if .Title}}
    <p class="docs-nav-section">{{.Title}}</p>
{{- end}}
    <ul>
{{- range .Pages}}
      <li><a href="{{pageURL .Slug}}"{{if eq .Slug $.Page.Slug}} aria-current="page"{{end}}>{{$.Label .}}</a></li>
{{- end}}
    </ul>
{{- end}}
{{- end}}
{{define "toc"}}<ul>
{{- range .Page.TOC}}
      <li><a href="#{{.ID}}">{{.Text}}</a></li>
{{- end}}
    </ul>
{{- end}}
`)

var notFoundTemplate = mustWithPartials("404", `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Page not found · mini</title>
<meta name="robots" content="noindex">
{{template "head-assets" .}}
</head>
<body>
<header class="band">
  {{template "top-nav" .}}
</header>
<main>
  <section class="section not-found" aria-labelledby="not-found-title">
    <h1 id="not-found-title">Page not found</h1>
    <p class="lead">There's no page at this address. It may have moved, or the link may have a typo.</p>
    <ul class="links">
      <li><a href="/"><strong>Home</strong><span>What mini does and how to install it</span></a></li>
      <li><a href="/docs/"><strong>Docs</strong><span>Setup, settings, logins and troubleshooting</span></a></li>
    </ul>
  </section>
</main>
{{template "footer" .}}
</body>
</html>
`)
