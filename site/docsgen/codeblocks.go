package main

import (
	highlighting "github.com/yuin/goldmark-highlighting/v2"
	"github.com/yuin/goldmark/util"
)

func renderCodeBlock(w util.BufWriter, block highlighting.CodeBlockContext, entering bool) {
	open, end := "", "\n"
	if !block.Highlighted() {
		open, end = "<pre><code>", "</code></pre>\n"
	}
	if isCopyable(block) {
		open = `<div class="code-block">` + open
		end += `<button type="button" class="copy">Copy</button></div>` + "\n"
	}
	if entering {
		_, _ = w.WriteString(open)
	} else {
		_, _ = w.WriteString(end)
	}
}

// isCopyable picks the blocks a reader would run or paste, which the docs give a language label.
// Output has no label, or is marked {.output} when it keeps one for its colors.
func isCopyable(block highlighting.CodeBlockContext) bool {
	if _, labelled := block.Language(); !labelled {
		return false
	}
	if attrs := block.Attributes(); attrs != nil {
		class, _ := attrs.GetString("class")
		name, _ := class.([]byte)
		return string(name) != "output"
	}
	return true
}
