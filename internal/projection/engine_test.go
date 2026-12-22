package projection_test

import (
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/projection"
)

var defaultLimits = &projection.Defaults{
	TextLimit:          1000,
	ContentFields:      []string{"body", "description", "text", "readme", "content", "message", "summary", "patch"},
	AutoStripThreshold: 500,
}

func TestPassthroughOnNoConfig(t *testing.T) {
	value := map[string]any{"status": "ok", "id": "abc"}
	result := projection.Apply(projection.Params{Value: value, Config: nil, Defaults: defaultLimits})

	if result.Summary == nil {
		t.Fatal("expected non-nil summary")
	}
	m := result.Summary.(map[string]any)
	if m["status"] != "ok" {
		t.Errorf("expected status=ok, got %v", m["status"])
	}
}

func TestListLimit(t *testing.T) {
	t.Run("per-projection limit produces truncation metadata", func(t *testing.T) {
		value := map[string]any{"steps": []any{"a", "b", "c", "d", "e"}}
		cfg := &config.ProjectionConfig{ListLimits: map[string]int{"steps": 2}}
		result := projection.Apply(
			projection.Params{Value: value, Config: cfg, Defaults: &projection.Defaults{TextLimit: 1000}},
		)
		m := result.Summary.(map[string]any)
		steps := m["steps"].([]any)
		if len(steps) != 2 {
			t.Errorf("expected 2 items (no sentinel), got %d", len(steps))
		}
		if len(result.Truncated) != 1 || result.Truncated[0].JQPath != ".steps" || result.Truncated[0].Items != 3 {
			t.Errorf("expected truncation metadata {.steps items:3}, got %v", result.Truncated)
		}
	})

	t.Run("no limit returns all items", func(t *testing.T) {
		value := map[string]any{"steps": []any{"a", "b", "c", "d", "e"}}
		result := projection.Apply(
			projection.Params{Value: value, Config: nil, Defaults: &projection.Defaults{TextLimit: 1000}},
		)
		m := result.Summary.(map[string]any)
		steps := m["steps"].([]any)
		if len(steps) != 5 {
			t.Errorf("expected all 5 items with no limit, got %d", len(steps))
		}
	})
}

func TestStringTruncation(t *testing.T) {
	// 2000 bytes of 'x' — no word/sentence boundaries, so truncation is exact at 100.
	long := strings.Repeat("x", 2000)
	value := map[string]any{"body": long}

	result := projection.Apply(
		projection.Params{Value: value, Config: nil, Defaults: &projection.Defaults{TextLimit: 100}},
	)
	m := result.Summary.(map[string]any)

	want := strings.Repeat("x", 100) + " [mini cut the remaining 1900 characters]"
	if m["body"] != want {
		t.Errorf("body = %q, want %q", m["body"], want)
	}
	if len(result.Truncated) != 1 || result.Truncated[0].Chars != 1900 {
		t.Errorf("truncated = %v, want [{.body chars:1900}]", result.Truncated)
	}
}

func TestStringTruncation_CJKUsesCharCount(t *testing.T) {
	// 700 CJK chars = 2100 bytes. A 2000-char limit should keep all 700 chars.
	cjk := strings.Repeat("中", 700)
	value := map[string]any{"body": cjk}
	result := projection.Apply(
		projection.Params{Value: value, Config: nil, Defaults: &projection.Defaults{TextLimit: 2000}},
	)
	m := result.Summary.(map[string]any)
	if m["body"] != cjk {
		t.Errorf("expected 700 CJK chars preserved, got %d chars", utf8.RuneCountInString(m["body"].(string)))
	}
	if len(result.Truncated) != 0 {
		t.Errorf("expected no truncation for 700 chars under 2000-char limit, got %v", result.Truncated)
	}
}

func TestStringTruncation_CJKTruncatesAtRuneCount(t *testing.T) {
	// 1000 CJK chars = 3000 bytes. A 500-char limit should keep 500 chars, not ~166.
	cjk := strings.Repeat("中", 1000)
	value := map[string]any{"body": cjk}
	result := projection.Apply(
		projection.Params{Value: value, Config: nil, Defaults: &projection.Defaults{TextLimit: 500}},
	)
	m := result.Summary.(map[string]any)
	want := strings.Repeat("中", 500) + " [mini cut the remaining 500 characters]"
	if m["body"] != want {
		t.Errorf("body = %q, want %q", m["body"], want)
	}
}

// A tool's outputSchema can declare a maxLength that the uncut text meets.
func TestStringTruncation_neverMakesATextLonger(t *testing.T) {
	for length := 100; length <= 200; length++ {
		text := strings.Repeat("中", length)
		result := projection.Apply(projection.Params{Value: text, Defaults: &projection.Defaults{TextLimit: 100}})
		got := result.Summary.(string)
		if utf8.RuneCountInString(got) > length {
			t.Errorf("a text of %d characters came back as %d", length, utf8.RuneCountInString(got))
		}
		if reported := len(result.Truncated) > 0; reported != (got != text) {
			t.Errorf("a text of %d characters: changed = %t, reported as cut = %t", length, got != text, reported)
		}
	}
}

func TestStringTruncation_marksOnlyWhatMiniCut(t *testing.T) {
	const mark = " [mini cut the remaining 400 characters]"
	for _, tc := range []struct {
		name string
		text string
		cfg  *config.ProjectionConfig
		want string
	}{
		{name: "a text within the limit that already ends in a mark", text: "short" + mark, want: "short" + mark},
		{
			name: "a cut text that already ended in a mark counts it as cut",
			text: strings.Repeat("x", 100+400-len(mark)) + mark,
			want: strings.Repeat("x", 100) + mark,
		},
		{
			name: "markup is stripped before the cut, so the mark stays",
			text: "<b>" + strings.Repeat("x", 500) + "</b>",
			cfg:  &config.ProjectionConfig{StripMarkup: true},
			want: strings.Repeat("x", 100) + mark,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := projection.Apply(projection.Params{
				Value: tc.text, Config: tc.cfg, Defaults: &projection.Defaults{TextLimit: 100},
			})
			if result.Summary != tc.want {
				t.Errorf("got %q\nwant %q", result.Summary, tc.want)
			}
		})
	}
}

func namedListLimitsApply(t *testing.T) projection.Result {
	t.Helper()
	cfg := &config.ProjectionConfig{ListLimits: map[string]int{"issues": 5}}
	value := map[string]any{
		"issues":     []any{1, 2, 3, 4, 5, 6, 7},
		"other_list": []any{"a", "b", "c", "d", "e"},
	}
	limits := &projection.Defaults{
		TextLimit:     1000,
		ContentFields: []string{}, AutoStripThreshold: 0,
	}
	return projection.Apply(projection.Params{Value: value, Config: cfg, Defaults: limits})
}

func TestNamedListLimit_namedLimitApplied(t *testing.T) {
	result := namedListLimitsApply(t)
	m := result.Summary.(map[string]any)
	issues := m["issues"].([]any)
	if len(issues) != 5 {
		t.Errorf("expected 5 items (no sentinel), got %d", len(issues))
	}
	if len(result.Truncated) != 1 || result.Truncated[0].JQPath != ".issues" || result.Truncated[0].Items != 2 {
		t.Errorf("expected truncation metadata {.issues items:2}, got %v", result.Truncated)
	}
}

func TestNamedListLimit_unlimitedForOtherFields(t *testing.T) {
	result := namedListLimitsApply(t)
	m := result.Summary.(map[string]any)
	other := m["other_list"].([]any)
	if len(other) != 5 {
		t.Errorf("expected all 5 items (no global limit), got %d", len(other))
	}
}

func TestNamedTextLimit(t *testing.T) {
	cfg := &config.ProjectionConfig{
		TextLimits: map[string]int{"body": 50},
	}
	long := strings.TrimSpace(strings.Repeat("word ", 20))
	value := map[string]any{
		"body":  long,
		"title": long,
	}

	result := projection.Apply(
		projection.Params{Value: value, Config: cfg, Defaults: &projection.Defaults{TextLimit: 1000}},
	)
	m := result.Summary.(map[string]any)

	// "word word ... word" with limit 50: truncateAtBoundary finds space at [49] → 49 chars kept.
	// long = 20 "word"s with 19 spaces = 99 chars total; removed = 99 - 49 = 50.
	wantBody := strings.TrimSpace(strings.Repeat("word ", 10)) + " [mini cut the remaining 50 characters]"
	if m["body"].(string) != wantBody {
		t.Errorf("body = %q, want %q", m["body"], wantBody)
	}
	if len(result.Truncated) != 1 || result.Truncated[0].JQPath != ".body" || result.Truncated[0].Chars != 50 {
		t.Errorf("truncated = %v, want [{.body chars:50}]", result.Truncated)
	}
	// title has no named limit — should pass through untruncated
	if m["title"].(string) != long {
		t.Errorf("title should not be truncated")
	}
}

func TestTruncateAtBoundary_utf8Safe(t *testing.T) {
	// "日本語" is 3 three-byte UTF-8 runes = 9 bytes.
	// With a byte limit that falls mid-rune, the result must be valid UTF-8.
	s := strings.Repeat("日本語", 200) // 600 runes, 1800 bytes
	cfg := &config.ProjectionConfig{TextLimits: map[string]int{"body": 100}}
	value := map[string]any{"body": s}
	result := projection.Apply(projection.Params{Value: value, Config: cfg, Defaults: defaultLimits})
	m := result.Summary.(map[string]any)
	truncated := m["body"].(string)
	if !utf8.ValidString(truncated) {
		t.Errorf("truncated string is not valid UTF-8: %q", truncated[:min(20, len(truncated))])
	}
}

func TestTruncateAtBoundary_exactLimitNotTruncated(t *testing.T) {
	s := strings.Repeat("x", 100)
	cfg := &config.ProjectionConfig{TextLimits: map[string]int{"body": 100}}
	result := projection.Apply(
		projection.Params{Value: map[string]any{"body": s}, Config: cfg, Defaults: defaultLimits},
	)
	m := result.Summary.(map[string]any)
	if got := m["body"].(string); got != s {
		t.Errorf("string at exact limit should be unchanged, got len=%d", len(got))
	}
	if len(result.Truncated) != 0 {
		t.Errorf("string at exact limit should produce no Truncated entry, got %v", result.Truncated)
	}
}

func TestArrayElementOmissionPath(t *testing.T) {
	long := strings.Repeat("x", 500)
	value := []any{long, long, "short"}

	result := projection.Apply(
		projection.Params{Value: value, Config: nil, Defaults: &projection.Defaults{TextLimit: 100}},
	)

	want := []projection.Truncation{{JQPath: ".[]", Indexes: []int{0, 1}, Chars: 800}}
	if !reflect.DeepEqual(result.Truncated, want) {
		t.Errorf("truncated = %v, want %v", result.Truncated, want)
	}
	marked := strings.Repeat("x", 100) + " [mini cut the remaining 400 characters]"
	if wantItems := []any{marked, marked, "short"}; !reflect.DeepEqual(result.Summary, wantItems) {
		t.Errorf("items = %q, want %q", result.Summary, wantItems)
	}
}

func TestArrayElementOmissionPathInsideObject(t *testing.T) {
	long := strings.Repeat("x", 500)
	value := map[string]any{
		"lines": []any{long, long},
	}

	result := projection.Apply(
		projection.Params{Value: value, Config: nil, Defaults: &projection.Defaults{TextLimit: 100}},
	)

	want := []projection.Truncation{{JQPath: ".lines[]", Indexes: []int{0, 1}, Chars: 800}}
	if !reflect.DeepEqual(result.Truncated, want) {
		t.Errorf("truncated = %v, want %v", result.Truncated, want)
	}
}

func TestTruncated_listsCutItemsInResultOrder(t *testing.T) {
	long := strings.Repeat("x", 300)
	defaults := &projection.Defaults{TextLimit: 100}
	cases := []struct {
		name  string
		value any
		cfg   *config.ProjectionConfig
		want  []projection.Truncation
	}{
		{
			name:  "one entry lists exactly the cut items in numeric order",
			value: map[string]any{"items": itemsWithLongBodyAt(12, long, 10, 3, 7)},
			want:  []projection.Truncation{{JQPath: ".items[].body", Indexes: []int{3, 7, 10}, Chars: 600}},
		},
		{
			name:  "cuts of different fields stay apart and [2] comes before [10]",
			value: map[string]any{"items": itemsWithFields(11, map[int]string{10: "note", 2: "title"}, long)},
			want: []projection.Truncation{
				{JQPath: ".items[2].title", Chars: 200},
				{JQPath: ".items[10].note", Chars: 200},
			},
		},
		{
			name:  "two varying indexes stay individual entries",
			value: map[string]any{"a": []any{map[string]any{"b": []any{long, long}}, map[string]any{"b": []any{long}}}},
			want: []projection.Truncation{
				{JQPath: ".a[0].b[0]", Chars: 200},
				{JQPath: ".a[0].b[1]", Chars: 200},
				{JQPath: ".a[1].b[0]", Chars: 200},
			},
		},
		{
			name: "a string cut and an array cut at the same shape do not merge",
			value: []any{
				map[string]any{"x": long},
				map[string]any{"x": []any{1, 2, 3}},
			},
			cfg: &config.ProjectionConfig{ListLimits: map[string]int{"x": 1}},
			want: []projection.Truncation{
				{JQPath: ".[0].x", Chars: 200},
				{JQPath: ".[1].x", Items: 2},
			},
		},
		{
			name: "a fixed index stays in the collapsed path",
			value: map[string]any{"a": []any{
				map[string]any{}, map[string]any{}, map[string]any{"b": itemsWithLongBodyAt(10, long, 5, 9)},
			}},
			want: []projection.Truncation{{JQPath: ".a[2].b[].body", Indexes: []int{5, 9}, Chars: 400}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := projection.Apply(projection.Params{Value: tc.value, Config: tc.cfg, Defaults: defaults}).Truncated
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("truncated = %v, want %v", got, tc.want)
			}
		})
	}
}

func itemsWithLongBodyAt(total int, long string, at ...int) []any {
	fields := make(map[int]string, len(at))
	for _, i := range at {
		fields[i] = "body"
	}
	return itemsWithFields(total, fields, long)
}

func itemsWithFields(total int, longField map[int]string, long string) []any {
	items := make([]any, total)
	for i := range items {
		item := map[string]any{"id": i}
		if field, ok := longField[i]; ok {
			item[field] = long
		}
		items[i] = item
	}
	return items
}

func TestElidedPathBracketNotationForNonIdentifierKey(t *testing.T) {
	value := map[string]any{
		"body text": strings.Repeat("x", 500),
		"normal":    strings.Repeat("x", 500),
	}
	result := projection.Apply(
		projection.Params{Value: value, Config: nil, Defaults: &projection.Defaults{TextLimit: 100}},
	)

	paths := make(map[string]bool)
	for _, o := range result.Truncated {
		paths[o.JQPath] = true
	}
	if !paths[`.["body text"]`] {
		t.Errorf("expected bracket notation for key with space, got paths %v", result.Truncated)
	}
	if !paths[".normal"] {
		t.Errorf("expected dot notation for identifier-safe key, got paths %v", result.Truncated)
	}
}

func TestDefaultListLimit(t *testing.T) {
	t.Run("default truncates root-level array", func(t *testing.T) {
		cfg := &config.ProjectionConfig{ListLimits: map[string]int{"default": 2}}
		value := []any{1, 2, 3, 4, 5}
		result := projection.Apply(
			projection.Params{Value: value, Config: cfg, Defaults: &projection.Defaults{TextLimit: 1000}},
		)
		arr := result.Summary.([]any)
		if len(arr) != 2 {
			t.Errorf("expected 2 items, got %d", len(arr))
		}
		if len(result.Truncated) != 1 || result.Truncated[0].Items != 3 || result.Truncated[0].JQPath != "." {
			t.Errorf("expected truncation {path:\".\", items:3}, got %v", result.Truncated)
		}
	})

	t.Run("default applies to unnamed arrays, named limit wins for named field", func(t *testing.T) {
		cfg := &config.ProjectionConfig{ListLimits: map[string]int{"default": 2, "labels": 5}}
		value := map[string]any{
			"labels": []any{1, 2, 3, 4, 5, 6, 7, 8},
			"other":  []any{"a", "b", "c", "d", "e"},
		}
		result := projection.Apply(
			projection.Params{Value: value, Config: cfg, Defaults: &projection.Defaults{TextLimit: 1000}},
		)
		m := result.Summary.(map[string]any)
		if len(m["labels"].([]any)) != 5 {
			t.Errorf("labels: expected 5 items (named limit), got %d", len(m["labels"].([]any)))
		}
		if len(m["other"].([]any)) != 2 {
			t.Errorf("other: expected 2 items (default limit), got %d", len(m["other"].([]any)))
		}
		if len(result.Truncated) != 2 {
			t.Fatalf("expected 2 truncation entries, got %v", result.Truncated)
		}
		if result.Truncated[0].JQPath != ".labels" || result.Truncated[0].Items != 3 {
			t.Errorf("truncated[0]: expected {.labels items:3}, got %v", result.Truncated[0])
		}
		if result.Truncated[1].JQPath != ".other" || result.Truncated[1].Items != 3 {
			t.Errorf("truncated[1]: expected {.other items:3}, got %v", result.Truncated[1])
		}
	})
}

func TestSlimKeepsFalseAndZeroValues(t *testing.T) {
	cfg := &config.ProjectionConfig{}
	value := map[string]any{
		"merged":   false,
		"draft":    false,
		"comments": float64(0),
		"stars":    float64(0),
		"title":    "fix issue",
	}
	result := projection.Apply(projection.Params{Value: value, Config: cfg, Defaults: defaultLimits})
	m := result.Summary.(map[string]any)
	for _, key := range []string{"merged", "draft", "comments", "stars"} {
		if _, ok := m[key]; !ok {
			t.Errorf("key %q should be present in projected output, not dropped", key)
		}
	}
}

func TestTopLevelString_longTruncatesWithDotPath(t *testing.T) {
	long := strings.Repeat("word ", 300) // 1500 runes, over defaultLimits.TextLimit=1000
	result := projection.Apply(projection.Params{Value: long, Config: nil, Defaults: defaultLimits})

	s, ok := result.Summary.(string)
	if !ok {
		t.Fatalf("expected string summary, got %T", result.Summary)
	}
	if utf8.RuneCountInString(s) >= 1500 {
		t.Error("expected truncation, summary is still full length")
	}
	if len(result.Truncated) != 1 {
		t.Fatalf("expected 1 truncation, got %d", len(result.Truncated))
	}
	if result.Truncated[0].JQPath != "." {
		t.Errorf("JQPath = %q, want %q", result.Truncated[0].JQPath, ".")
	}
	if result.Truncated[0].Chars <= 0 {
		t.Errorf("Chars = %d, expected > 0", result.Truncated[0].Chars)
	}
}

func TestTopLevelString_shortPassesThrough(t *testing.T) {
	short := "hello world"
	result := projection.Apply(projection.Params{Value: short, Config: nil, Defaults: defaultLimits})

	s, ok := result.Summary.(string)
	if !ok {
		t.Fatalf("expected string summary, got %T", result.Summary)
	}
	if s != short {
		t.Errorf("short string changed: got %q, want %q", s, short)
	}
	if len(result.Truncated) != 0 {
		t.Errorf("expected no truncations for short string, got %v", result.Truncated)
	}
}

func TestTopLevelScalar_passesThrough(t *testing.T) {
	for _, v := range []any{float64(42), true, false, nil} {
		result := projection.Apply(projection.Params{Value: v, Config: nil, Defaults: defaultLimits})
		if result.Summary != v {
			t.Errorf("scalar %v changed to %v", v, result.Summary)
		}
		if len(result.Truncated) != 0 {
			t.Errorf("scalar %v produced unexpected truncations", v)
		}
	}
}

func TestTopLevelString_markupTreatedAsPlainString(t *testing.T) {
	// Mini does not parse or strip markup in top-level strings — only in string
	// fields within objects (where the HTML/MD stripping logic runs). This test
	// documents that behavior as intentional: truncation is by rune count only.
	xml := strings.Repeat("<item>value</item>", 200) // 3600 chars, over defaultLimits.TextLimit=1000
	result := projection.Apply(projection.Params{Value: xml, Config: nil, Defaults: defaultLimits})

	s, ok := result.Summary.(string)
	if !ok {
		t.Fatalf("expected string summary, got %T", result.Summary)
	}
	// String must be truncated but markup must not be stripped.
	if utf8.RuneCountInString(s) >= 3600 {
		t.Error("expected top-level XML string to be truncated")
	}
	if !strings.Contains(s, "<item>") {
		t.Error("markup should be preserved in top-level string (no HTML stripping at root level)")
	}
	if len(result.Truncated) == 0 {
		t.Error("expected truncation metadata for oversized top-level string")
	}
}

func TestIncludeFilter(t *testing.T) {
	cfg := &config.ProjectionConfig{IncludeOnly: []string{"status", "branch"}}
	value := map[string]any{
		"status": "failed",
		"branch": "main",
		"env":    map[string]any{"SECRET": "password"},
	}

	result := projection.Apply(projection.Params{Value: value, Config: cfg, Defaults: defaultLimits})
	m := result.Summary.(map[string]any)

	if _, ok := m["env"]; ok {
		t.Error("env should be excluded by include filter")
	}
	if m["status"] != "failed" {
		t.Errorf("expected status=failed, got %v", m["status"])
	}
}

func TestIncludeFilterOnlyTopLevel_excludesNonListed(t *testing.T) {
	cfg := &config.ProjectionConfig{IncludeOnly: []string{"issues", "totalCount"}}
	value := map[string]any{
		"issues":     []any{map[string]any{"number": 1, "title": "Bug report", "state": "open"}},
		"totalCount": 42,
		"pageInfo":   map[string]any{"hasNextPage": true},
	}
	result := projection.Apply(projection.Params{Value: value, Config: cfg, Defaults: defaultLimits})
	m := result.Summary.(map[string]any)
	if _, ok := m["pageInfo"]; ok {
		t.Error("pageInfo should be excluded by include filter")
	}
	if m["totalCount"] == nil {
		t.Error("totalCount should be included")
	}
}

func TestIncludeFilterOnlyTopLevel_preservesNestedFields(t *testing.T) {
	cfg := &config.ProjectionConfig{IncludeOnly: []string{"issues"}}
	value := map[string]any{
		"issues": []any{map[string]any{"number": 1, "title": "Bug report", "state": "open"}},
	}
	result := projection.Apply(projection.Params{Value: value, Config: cfg, Defaults: defaultLimits})
	m := result.Summary.(map[string]any)
	issues, ok := m["issues"].([]any)
	if !ok || len(issues) == 0 {
		t.Fatal("issues array should be present and non-empty")
	}
	issue := issues[0].(map[string]any)
	for _, key := range []string{"number", "title", "state"} {
		if issue[key] == nil {
			t.Errorf("%s inside issue should not be stripped by include filter", key)
		}
	}
}

func nestedAlternating(containers int, text string) any {
	var value any = map[string]any{"s": text}
	for level := containers - 1; level > 0; level-- {
		if level%2 == 0 {
			value = map[string]any{"a": value}
		} else {
			value = []any{value}
		}
	}
	return value
}

func innermostText(value any) string {
	for {
		switch v := value.(type) {
		case map[string]any:
			if s, ok := v["s"].(string); ok {
				return s
			}
			value = v["a"]
		case []any:
			value = v[0]
		default:
			return ""
		}
	}
}

func TestApply_leavesValuesPastTheNestingBoundUnprojected(t *testing.T) {
	const bound = 128
	long := strings.Repeat("x", 2000)
	for _, tc := range []struct {
		containers int
		wantCut    bool
	}{
		{containers: bound, wantCut: true},
		{containers: bound + 1, wantCut: false},
	} {
		result := projection.Apply(
			projection.Params{
				Value:    nestedAlternating(tc.containers, long),
				Config:   nil,
				Defaults: &projection.Defaults{TextLimit: 100},
			},
		)

		if cut := len(innermostText(result.Summary)) < len(long); cut != tc.wantCut {
			t.Errorf("%d containers deep: string cut = %v, want %v", tc.containers, cut, tc.wantCut)
		}
		if recorded := len(result.Truncated) > 0; recorded != tc.wantCut {
			t.Errorf(
				"%d containers deep: truncations = %v, want recorded = %v",
				tc.containers,
				result.Truncated,
				tc.wantCut,
			)
		}
	}
}
