package projection_test

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/projection"
)

var docTextLimits = &projection.Defaults{TextLimit: 100, DocTextLimit: 1000}

var longText = strings.Repeat("x", 5000)

func TestDocText_theNamedStringGetsTheDocTextLimit(t *testing.T) {
	cases := []struct {
		name        string
		value       any
		cfg         *config.ProjectionConfig
		defaults    *projection.Defaults
		docText     []string
		keptRunesAt map[string]int
	}{
		{
			name:        "the named nested field gets the doc text limit and the other long field the text limit",
			value:       map[string]any{"other": longText, "page": map[string]any{"id": "p1", "body": longText}},
			docText:     []string{"page", "body"},
			keptRunesAt: map[string]int{"page.body": 1000, "other": 100},
		},
		{
			name:        "a bare string named by the empty path gets the doc text limit",
			value:       longText,
			keptRunesAt: map[string]int{"": 1000},
		},
		{
			name:        "the named field's own text_limits entry wins",
			value:       map[string]any{"body": longText},
			cfg:         &config.ProjectionConfig{TextLimits: map[string]int{"body": 50}},
			docText:     []string{"body"},
			keptRunesAt: map[string]int{"body": 50},
		},
		{
			name:        "a zero doc text limit leaves the named field at the text limit",
			value:       map[string]any{"body": longText},
			defaults:    &projection.Defaults{TextLimit: 100, DocTextLimit: 0},
			docText:     []string{"body"},
			keptRunesAt: map[string]int{"body": 100},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result := projection.Apply(projection.Params{
				Value: tc.value, Config: tc.cfg, Defaults: orDocTextLimits(tc.defaults),
				DocText: &projection.DocText{Path: tc.docText},
			})
			for path, want := range tc.keptRunesAt {
				if got := keptRunes(t, result.Summary, path); got != want {
					t.Errorf("%q keeps %d runes, want %d", path, got, want)
				}
			}
		})
	}
}

func TestDocText_longStringsOutsideListsFollowWhatProjectionKeeps(t *testing.T) {
	cases := []struct {
		name     string
		value    any
		cfg      *config.ProjectionConfig
		defaults *projection.Defaults
		want     [][]string
	}{
		{
			name:  "a long nested field beside short ones",
			value: map[string]any{"title": "t", "page": map[string]any{"id": "p1", "body": longText}},
			want:  [][]string{{"page", "body"}},
		},
		{
			name:  "a long field inside a list is left out",
			value: map[string]any{"body": longText, "comments": []any{map[string]any{"body": longText}}},
			want:  [][]string{{"body"}},
		},
		{
			name:  "an excluded field is left out",
			value: map[string]any{"keep": longText, "drop": longText},
			cfg:   &config.ProjectionConfig{Exclude: []string{"drop"}},
			want:  [][]string{{"keep"}},
		},
		{
			name:  "a field include_only drops is left out",
			value: map[string]any{"body": longText, "other": longText},
			cfg:   &config.ProjectionConfig{IncludeOnly: []string{"body"}},
			want:  [][]string{{"body"}},
		},
		{
			name:  "a field with its own text_limits entry still counts",
			value: map[string]any{"body": longText},
			cfg:   &config.ProjectionConfig{TextLimits: map[string]int{"body": 50}},
			want:  [][]string{{"body"}},
		},
		{
			name: "markup that strips to under the text limit is left out",
			value: map[string]any{
				"html": `<p>hi <img src="data:image/png;base64,` + strings.Repeat("A", 500) + `"></p>`,
				"body": longText,
			},
			cfg:  &config.ProjectionConfig{StripMarkup: true},
			want: [][]string{{"body"}},
		},
		{
			name:  "a string nested past the projection's nesting bound is left out",
			value: map[string]any{"body": longText, "deep": nestedUnder(130, longText)},
			want:  [][]string{{"body"}},
		},
		{
			name:  "length counts runes, not bytes",
			value: map[string]any{"short": strings.Repeat("é", 60), "body": strings.Repeat("é", 150)},
			want:  [][]string{{"body"}},
		},
		{
			name:     "a zero doc text limit records none",
			value:    map[string]any{"body": longText},
			defaults: &projection.Defaults{TextLimit: 100, DocTextLimit: 0},
			want:     nil,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := projection.Apply(
				projection.Params{Value: tc.value, Config: tc.cfg, Defaults: orDocTextLimits(tc.defaults)},
			)
			if !slices.EqualFunc(got.LongStringsOutsideLists, tc.want, slices.Equal) {
				t.Errorf("long strings = %q, want %q", got.LongStringsOutsideLists, tc.want)
			}
		})
	}
}

func TestDocText_recordsAtMostTwoLongStrings(t *testing.T) {
	value := map[string]any{"a": longText, "b": longText, "c": longText}
	got := projection.Apply(projection.Params{Value: value, Defaults: docTextLimits})
	if n := len(got.LongStringsOutsideLists); n != 2 {
		t.Errorf("recorded %d long strings, want 2", n)
	}
}

func orDocTextLimits(d *projection.Defaults) *projection.Defaults {
	if d == nil {
		return docTextLimits
	}
	return d
}

func nestedUnder(depth int, leaf any) any {
	for range depth {
		leaf = map[string]any{"n": leaf}
	}
	return leaf
}

func keptRunes(t *testing.T, summary any, dotted string) int {
	t.Helper()
	if dotted != "" {
		for _, segment := range strings.Split(dotted, ".") {
			summary = childAt(t, summary, segment)
		}
	}
	text, ok := summary.(string)
	if !ok {
		t.Fatalf("%q is %T, want a string", dotted, summary)
	}
	kept, _, _ := strings.Cut(text, " [mini cut")
	return utf8.RuneCountInString(kept)
}

func childAt(t *testing.T, value any, segment string) any {
	t.Helper()
	if index, err := strconv.Atoi(segment); err == nil {
		list, ok := value.([]any)
		if !ok || index >= len(list) {
			t.Fatalf("no list item %d in %v", index, value)
		}
		return list[index]
	}
	fields, ok := value.(map[string]any)
	if !ok {
		t.Fatalf("no field %q in %v", segment, value)
	}
	return fields[segment]
}
