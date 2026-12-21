//go:build test

package invoke_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/invoke"
	"github.com/getfusi/mini/internal/projection"
	"github.com/getfusi/mini/internal/toolresult"
)

var docTextLimits = &projection.Defaults{StringLimit: 100, DocTextLimit: 1000}

// The test lives here because invoke can import toolresult, so one test reaches both paths.
func TestDocText_proxyAndMiniCallKeepTheSameTextWhole(t *testing.T) {
	text := func(c string) string { return `{"type":"text","text":"` + strings.Repeat(c, 3000) + `"}` }
	jsonText := func(c string) string {
		return `{"type":"text","text":"{\"title\":\"t\",\"body\":\"` + strings.Repeat(c, 3000) + `\"}"}`
	}
	file := `{"type":"resource","resource":{"uri":"file:///a.txt","text":"` + strings.Repeat("f", 3000) + `"}}`
	note := `{"type":"text","text":"a short note"}`
	object := `{"title":"t","body":"` + strings.Repeat("s", 3000) + `"}`
	cases := []struct {
		name   string
		raw    string
		raised map[rune]bool
	}{
		{"a single plain text block", `{"content":[` + text("a") + `]}`, map[rune]bool{'a': true}},
		{"a single JSON text block's one long field", `{"content":[` + jsonText("b") + `]}`, map[rune]bool{'b': true}},
		{
			"two long plain text blocks",
			`{"content":[` + text("a") + `,` + text("c") + `]}`,
			map[rune]bool{'a': false, 'c': false},
		},
		{"a short note beside a long file", `{"content":[` + note + `,` + file + `]}`, map[rune]bool{'f': true}},
		{"a lone resource block", `{"content":[` + file + `]}`, map[rune]bool{'f': true}},
		{
			"a short note beside a JSON text block's one long field",
			`{"content":[` + note + `,` + jsonText("b") + `]}`,
			map[rune]bool{'b': true},
		},
		{
			"a long plain text block beside a JSON text block's long field",
			`{"content":[` + text("a") + `,` + jsonText("b") + `]}`,
			map[rune]bool{'a': false, 'b': false},
		},
		{
			"structuredContent's one long field and its mirror",
			`{"structuredContent":` + object + `,"content":[{"type":"text","text":` + quoted(t, object) + `}]}`,
			map[rune]bool{'s': true},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			outputs := map[string]string{"proxy": proxyOutput(t, tc.raw), "mini call": miniCallOutput(t, tc.raw)}
			for path, out := range outputs {
				for c, raised := range tc.raised {
					if got := longestRun(out, c) > docTextLimits.StringLimit; got != raised {
						t.Errorf("%s: %q kept past the string limit = %v, want %v: %.120s", path, c, got, raised, out)
					}
				}
			}
		})
	}
}

func proxyOutput(t *testing.T, raw string) string {
	t.Helper()
	shaped, err := toolresult.Shape(toolresult.ShapeParams{
		Raw: json.RawMessage(raw), Defaults: docTextLimits, Writer: keyOnlyWriter{},
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(shaped.Raw)
}

func miniCallOutput(t *testing.T, raw string) string {
	t.Helper()
	env, err := invoke.Invoke(context.Background(), invoke.InvokeParams{
		Conn: fakeConn("tools/call", raw), Tool: "get", ProjDefs: docTextLimits, Builder: noopBuilder(t),
	})
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(env.Data)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

type keyOnlyWriter struct{}

func (keyOnlyWriter) WriteRaw([]byte) (string, error) { return "key", nil }

func quoted(t *testing.T, s string) string {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func longestRun(s string, c rune) int {
	longest, current := 0, 0
	for _, r := range s {
		if r != c {
			current = 0
			continue
		}
		current++
		longest = max(longest, current)
	}
	return longest
}
