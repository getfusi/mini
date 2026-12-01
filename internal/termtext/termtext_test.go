package termtext_test

import (
	"testing"

	"github.com/getfusi/mini/internal/termtext"
)

func TestSafe_ControlAndBidiCharacters_AreShownEscaped(t *testing.T) {
	for in, want := range map[string]string{
		"clip\x1b]52;c;Y3VybA==\x07board": `clip\x1b]52;c;Y3VybA==\x07board`,
		"erase\x1b[2K\rPASS":              `erase\x1b[2K\rPASS`,
		"c1\u009b31m":                     `c1\u009b31m`,
		"del\x7f":                         `del\x7f`,
		"rtl\u202egnp.exe":                `rtl\u202egnp.exe`,
		"bad\xffbyte":                     `bad\xffbyte`,
	} {
		if got := termtext.Safe(in); got != want {
			t.Errorf("Safe(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSafe_OrdinaryText_IsUnchanged(t *testing.T) {
	for _, in := range []string{"Lists issues.\n\tPaginated.", "Café — naïve 日本語", "a b", ""} {
		if got := termtext.Safe(in); got != in {
			t.Errorf("Safe(%q) = %q, want it unchanged", in, got)
		}
	}
}

func TestLine_NewlinesAndTabs_AreShownEscaped(t *testing.T) {
	if got, want := termtext.Line("name\tcol\nnext\x1b"), `name\tcol\nnext\x1b`; got != want {
		t.Errorf("Line = %q, want %q", got, want)
	}
}
