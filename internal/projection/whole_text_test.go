package projection_test

import (
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/projection"
)

var wholeTextLimits = &projection.Defaults{StringLimit: 100, WholeTextLimit: 1000}

var longText = strings.Repeat("x", 5000)

type wholeTextCase struct {
	name     string
	value    any
	cfg      *config.ProjectionConfig
	defaults *projection.Defaults
	// the empty path is the value itself
	keptRunesAt map[string]int
}

func checkWholeTextCases(t *testing.T, cases []wholeTextCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			defaults := tc.defaults
			if defaults == nil {
				defaults = wholeTextLimits
			}
			result := projection.ApplyWholeText(tc.value, tc.cfg, defaults)
			for path, want := range tc.keptRunesAt {
				if got := keptRunes(t, result.Summary, path); got != want {
					t.Errorf("%q keeps %d runes, want %d", path, got, want)
				}
			}
		})
	}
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
	return utf8.RuneCountInString(text)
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

func TestWholeText_theOneLongStringIsPicked(t *testing.T) {
	checkWholeTextCases(t, []wholeTextCase{
		{
			name:        "one long nested field beside short ones gets the whole-text limit",
			value:       map[string]any{"title": "t", "page": map[string]any{"id": "p1", "body": longText}},
			keptRunesAt: map[string]int{"page.body": 1000},
		},
		{
			name:        "two long top-level fields are each cut at the string limit",
			value:       map[string]any{"a": longText, "b": longText},
			keptRunesAt: map[string]int{"a": 100, "b": 100},
		},
		{
			name:        "a long field inside a one-item list is cut at the string limit",
			value:       map[string]any{"comments": []any{map[string]any{"body": longText}}},
			keptRunesAt: map[string]int{"comments.0.body": 100},
		},
		{
			name: "a long top-level field beside a long list item gets only the top-level field",
			value: map[string]any{
				"body":     longText,
				"comments": []any{map[string]any{"body": longText}},
			},
			keptRunesAt: map[string]int{"body": 1000, "comments.0.body": 100},
		},
	})
}

func TestWholeText_fieldsARuleDropsDoNotCount(t *testing.T) {
	checkWholeTextCases(t, []wholeTextCase{
		{
			name:        "exclude removes one of two long fields, so the other gets the whole-text limit",
			value:       map[string]any{"keep": longText, "drop": longText},
			cfg:         &config.ProjectionConfig{Exclude: []string{"drop"}},
			keptRunesAt: map[string]int{"keep": 1000},
		},
		{
			name:        "include_only keeps one of two long top-level fields, so that one gets the whole-text limit",
			value:       map[string]any{"body": longText, "other": longText},
			cfg:         &config.ProjectionConfig{IncludeOnly: []string{"body"}},
			keptRunesAt: map[string]int{"body": 1000},
		},
	})
}

func TestWholeText_perFieldLimitsAndTheOffSwitch(t *testing.T) {
	checkWholeTextCases(t, []wholeTextCase{
		{
			name:        "string_limits names the sole long field, so its limit wins",
			value:       map[string]any{"body": longText},
			cfg:         &config.ProjectionConfig{StringLimits: map[string]int{"body": 50}},
			keptRunesAt: map[string]int{"body": 50},
		},
		{
			name:        "a zero whole-text limit leaves the sole long field at the string limit",
			value:       map[string]any{"body": longText},
			defaults:    &projection.Defaults{StringLimit: 100, WholeTextLimit: 0},
			keptRunesAt: map[string]int{"body": 100},
		},
	})
}

func TestWholeText_countsRunesNotBytes(t *testing.T) {
	checkWholeTextCases(t, []wholeTextCase{
		{
			name:        "150 two-byte runes alone are kept whole",
			value:       map[string]any{"body": strings.Repeat("é", 150)},
			keptRunesAt: map[string]int{"body": 150},
		},
		{
			name: "60 two-byte runes are not long, so the 150-rune field is the sole long one",
			value: map[string]any{
				"short": strings.Repeat("é", 60),
				"body":  strings.Repeat("é", 150),
			},
			keptRunesAt: map[string]int{"body": 150},
		},
	})
}

func TestWholeText_aBareStringAndAWrappedResult(t *testing.T) {
	checkWholeTextCases(t, []wholeTextCase{
		{name: "a bare long string gets the whole-text limit", value: longText, keptRunesAt: map[string]int{"": 1000}},
		{
			name:        "a lone result wrapper gets the whole-text limit",
			value:       map[string]any{"result": longText},
			keptRunesAt: map[string]int{"result": 1000},
		},
	})
}
