package main

import (
	"bytes"
	"html/template"
	"os"
	"strings"
)

const siteURL = "https://mini.getfusi.com"

type layoutData struct {
	Page  page
	Pages []page
}

type navGroup struct {
	Title string
	Pages []page
}

func (d layoutData) DocsCurrent() bool { return d.Page.Slug == "README" }

func (d layoutData) Groups() []navGroup {
	var groups []navGroup
	for _, p := range d.Pages {
		if len(groups) == 0 || groups[len(groups)-1].Title != p.Section {
			groups = append(groups, navGroup{Title: p.Section})
		}
		last := &groups[len(groups)-1]
		last.Pages = append(last.Pages, p)
	}
	return groups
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

func (d layoutData) CanonicalURL() string { return siteURL + pageURL(d.Page.Slug) }

func (d layoutData) SourceURL() string {
	if dir, ok := generatedFrom[d.Page.Slug]; ok {
		return strings.Replace(repoDocs, "/blob/", "/tree/", 1) + dir
	}
	return repoDocs + "docs/" + d.Page.Slug + ".md"
}

func (d layoutData) SourceLabel() string {
	if dir, ok := generatedFrom[d.Page.Slug]; ok {
		return "Generated from the commands in " + dir
	}
	return "Edit this page on GitHub"
}

func (d layoutData) HasTOC() bool { return len(d.Page.TOC) >= 2 }

func (d layoutData) Heading() template.HTML {
	heading, _ := d.splitBody()
	return heading
}

func (d layoutData) Content() template.HTML {
	_, content := d.splitBody()
	return content
}

func (d layoutData) splitBody() (heading, content template.HTML) {
	before, after, found := strings.Cut(string(d.Page.Body), "</h1>")
	if !found {
		return "", d.Page.Body
	}
	return template.HTML(
			before + "</h1>",
		), template.HTML(
			after,
		) //nolint:gosec // Both halves come from the rendered page.
}

func executeTo(path string, t *template.Template, data any) error {
	var out bytes.Buffer
	if err := t.Execute(&out, data); err != nil {
		return err
	}
	return os.WriteFile(path, out.Bytes(), 0o644)
}

var funcs = template.FuncMap{"pageURL": pageURL}

var partials = template.Must(template.New("partials").Funcs(funcs).Parse(`
{{- define "head-assets"}}<meta name="color-scheme" content="light dark">
<link rel="icon" href="/favicon.ico" sizes="32x32">
<link rel="icon" href="/favicon-32.png" type="image/png" sizes="32x32">
<link rel="apple-touch-icon" href="/apple-touch-icon.png">
<link rel="preload" href="/fonts/archivo.woff2" as="font" type="font/woff2" crossorigin>
<link rel="stylesheet" href="/style.css">
{{- end}}
{{- define "top-nav"}}<nav class="top" aria-label="Main">
    <a class="wordmark" href="/" aria-label="mini home">
      <img class="mark" src="/mini-mark.webp" alt="" width="33" height="22">
      <span>mini</span>
    </a>
    <div class="top-links">
      <a href="/docs/"{{if .DocsCurrent}} aria-current="page"{{end}}>Docs</a>
      <a href="https://github.com/getfusi/mini">GitHub</a>
    </div>
  </nav>
{{- end}}
{{- define "footer"}}<footer class="footer">
  <p>mini is open source under the <a href="https://github.com/getfusi/mini/blob/main/LICENSE">MIT license</a>. © 2026 The mini authors.</p>
  <p><a class="made-by" href="https://getfusi.com"><img src="/fusi-icon.webp" alt="" width="20" height="20">mini is made by fusi</a></p>
</footer>
{{- end}}
{{- define "copy-script"}}<p class="visually-hidden" role="status" id="copy-status"></p>
<script>
const copyStatus = document.getElementById("copy-status");
for (const button of document.querySelectorAll("button.copy")) {
  button.addEventListener("click", async () => {
    const text = button.previousElementSibling.textContent.replace(/\n$/, "");
    try {
      await navigator.clipboard.writeText(text);
      button.textContent = "Copied";
    } catch {
      button.textContent = "Select and copy";
    }
    copyStatus.textContent = button.textContent;
    setTimeout(() => { button.textContent = "Copy"; copyStatus.textContent = ""; }, 2000);
  });
}
</script>
{{- end}}`))

func withPartials(name, src string) (*template.Template, error) {
	t, err := partials.Clone()
	if err != nil {
		return nil, err
	}
	return t.New(name).Parse(src)
}

func mustWithPartials(name, src string) *template.Template {
	return template.Must(withPartials(name, src))
}
