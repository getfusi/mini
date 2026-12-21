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

func TestDocText_whatProxyAndMiniCallKeepWhole(t *testing.T) {
	text := func(c string) string { return `{"type":"text","text":"` + strings.Repeat(c, 3000) + `"}` }
	jsonText := func(c string) string {
		return `{"type":"text","text":"{\"title\":\"t\",\"body\":\"` + strings.Repeat(c, 3000) + `\"}"}`
	}
	file := `{"type":"resource","resource":{"uri":"file:///a.txt","text":"` + strings.Repeat("f", 3000) + `"}}`
	note := `{"type":"text","text":"a short note"}`
	object := `{"title":"t","body":"` + strings.Repeat("s", 3000) + `"}`
	documentAndList := `{"type":"text","text":` + quoted(t, `{"document":"`+strings.Repeat("d", 800)+
		`","items":[{"text":"`+strings.Repeat("i", 3000)+`"},{"text":"`+strings.Repeat("i", 3000)+`"}]}`) + `}`
	cases := []struct {
		name     string
		raw      string
		raised   map[rune]bool
		miniCall map[rune]bool // nil when mini call keeps what the proxy keeps
	}{
		{
			name:     "a single plain text block",
			raw:      `{"content":[` + text("a") + `]}`,
			raised:   map[rune]bool{'a': true},
			miniCall: nil,
		},
		{
			name:     "a single JSON text block's one long field",
			raw:      `{"content":[` + jsonText("b") + `]}`,
			raised:   map[rune]bool{'b': true},
			miniCall: nil,
		},
		{
			name:     "two long plain text blocks",
			raw:      `{"content":[` + text("a") + `,` + text("c") + `]}`,
			raised:   map[rune]bool{'a': false, 'c': false},
			miniCall: nil,
		},
		{
			name:     "a short note beside a long file",
			raw:      `{"content":[` + note + `,` + file + `]}`,
			raised:   map[rune]bool{'f': true},
			miniCall: nil,
		},
		{
			name:     "a lone resource block",
			raw:      `{"content":[` + file + `]}`,
			raised:   map[rune]bool{'f': true},
			miniCall: nil,
		},
		{
			name:     "a JSON text block's one long field beside a note: only the proxy keeps it, mini call cuts the block's text",
			raw:      `{"content":[` + note + `,` + jsonText("b") + `]}`,
			raised:   map[rune]bool{'b': true},
			miniCall: map[rune]bool{'b': false},
		},
		{
			name:     "a JSON text block's long field and long list items beside a note: only the proxy keeps the field",
			raw:      `{"content":[` + note + `,` + documentAndList + `]}`,
			raised:   map[rune]bool{'d': true, 'i': false},
			miniCall: map[rune]bool{'d': false, 'i': false},
		},
		{
			name:     "a long plain text block beside a JSON text block's long field",
			raw:      `{"content":[` + text("a") + `,` + jsonText("b") + `]}`,
			raised:   map[rune]bool{'a': false, 'b': false},
			miniCall: nil,
		},
		{
			name: "structuredContent's one long field and its mirror",
			raw: `{"structuredContent":` + object + `,"content":[{"type":"text","text":` + quoted(
				t,
				object,
			) + `}]}`,
			raised:   map[rune]bool{'s': true},
			miniCall: nil,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			miniCall := tc.miniCall
			if miniCall == nil {
				miniCall = tc.raised
			}
			keptWhole{path: "proxy", raised: tc.raised}.check(t, proxyOutput(t, tc.raw))
			keptWhole{path: "mini call", raised: miniCall}.check(t, miniCallOutput(t, tc.raw))
		})
	}
}

type keptWhole struct {
	path   string
	raised map[rune]bool
}

func (k keptWhole) check(t *testing.T, out string) {
	t.Helper()
	for c, want := range k.raised {
		if got := longestRun(out, c) > docTextLimits.StringLimit; got != want {
			t.Errorf("%s: %q kept past the string limit = %v, want %v: %.120s", k.path, c, got, want, out)
		}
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
