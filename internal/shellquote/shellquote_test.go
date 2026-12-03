package shellquote_test

import (
	"testing"

	"github.com/getfusi/mini/internal/shellquote"
)

func TestWord(t *testing.T) {
	for in, want := range map[string]string{
		"/usr/bin/mini": "/usr/bin/mini", "a b": "'a b'", "it's": `'it'\''s'`, "/opt/$HOME/mini": "'/opt/$HOME/mini'",
		"": "''",
	} {
		if got := shellquote.Word(in); got != want {
			t.Errorf("Word(%q) = %q, want %q", in, got, want)
		}
	}
}
