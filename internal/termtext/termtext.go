// Package termtext makes text from upstream servers safe to print to a terminal.
package termtext

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Safe shows control characters, bidi controls and invalid bytes as Go escapes, keeping newlines
// and tabs. Terminals act on escape sequences: an upstream could set the clipboard (OSC 52),
// plant a link whose text lies (OSC 8), or erase a line to hide a tool or fake a PASS.
func Safe(s string) string { return escapeWhere(s, needsEscape) }

// Line is Safe for one table cell or line: it escapes newlines and tabs too.
func Line(s string) string {
	return escapeWhere(s, func(r rune) bool { return r == '\n' || r == '\t' || needsEscape(r) })
}

func escapeWhere(s string, escapes func(rune) bool) string {
	if !strings.ContainsFunc(s, escapes) && utf8.ValidString(s) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && size == 1:
			fmt.Fprintf(&b, `\x%02x`, s[i])
		case escapes(r):
			b.WriteString(escape(r))
		default:
			b.WriteRune(r)
		}
		i += size
	}
	return b.String()
}

func needsEscape(r rune) bool {
	if r == '\n' || r == '\t' {
		return false
	}
	return !unicode.IsGraphic(r) || unicode.Is(unicode.Bidi_Control, r)
}

func escape(r rune) string {
	switch r {
	case '\r':
		return `\r`
	case '\n':
		return `\n`
	case '\t':
		return `\t`
	}
	switch {
	case r < 0x80:
		return fmt.Sprintf(`\x%02x`, r)
	default:
		return fmt.Sprintf(`\u%04x`, r)
	}
}
