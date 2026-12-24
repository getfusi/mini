//go:build test

package toolresult

import (
	"encoding/json"
	"runtime"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/projection"
)

// Long enough that cutting it to five characters outweighs its mark but not the notice.
var shortBody = strings.Repeat("abcdefghij", 10)

func TestShape_aCutThatDoesNotPayForItsNotice_isNotMade(t *testing.T) {
	raw := json.RawMessage(`{"content":[{"type":"text","text":"{\"id\":1,\"body\":\"` + shortBody + `\"}"}]}`)
	shaped, store := shapeWithDefaults(t, raw, bodyLimit)
	if string(shaped.Raw) != string(raw) {
		t.Fatalf(
			"a 95-char cut costs more than its notice, so the result should be unchanged:\n got %s\nwant %s",
			shaped.Raw,
			raw,
		)
	}
	if n := countFiles(t, store.Dir()); n != 0 {
		t.Errorf("a result returned unchanged needs no recovery file, found %d", n)
	}
}

func TestShape_aSmallExclusion_isAppliedWithoutANotice(t *testing.T) {
	raw := json.RawMessage(`{"content":[{"type":"text","text":"{\"id\":1,\"token\":\"t0k3n\"}"}]}`)
	shaped, _ := shapeWithDefaults(t, raw, &config.ProjectionConfig{Exclude: []string{"token"}})
	want := `{"content":[{"type":"text","text":"{\"id\":1}"}]}`
	if string(shaped.Raw) != want {
		t.Fatalf(
			"an excluded field must be left out of the result, even when its notice would not pay:\n got %s\nwant %s",
			shaped.Raw,
			want,
		)
	}
}

func TestShape_aSmallExclusionWithASmallCut_keepsTheExclusionAndTheFullText(t *testing.T) {
	raw := json.RawMessage(
		`{"content":[{"type":"text","text":"{\"body\":\"` + shortBody + `\",\"token\":\"t0k3n\"}"}]}`,
	)
	cfg := &config.ProjectionConfig{Exclude: []string{"token"}, TextLimits: map[string]int{"body": 5}}
	shaped, _ := shapeWithDefaults(t, raw, cfg)
	want := `{"content":[{"type":"text","text":"{\"body\":\"` + shortBody + `\"}"}]}`
	if string(shaped.Raw) != want {
		t.Fatalf("got %s\nwant %s", shaped.Raw, want)
	}
}

func TestShape_aResultIsNeverLargerThanTheUpstreams(t *testing.T) {
	for _, tc := range []struct {
		name string
		cfg  *config.ProjectionConfig
	}{
		{name: "text limit", cfg: bodyLimit},
		{name: "list limit", cfg: listLimit},
		{name: "exclusion", cfg: &config.ProjectionConfig{Exclude: []string{"[].id"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, size := range []int{1, 3, 10, 30, 100, 300} {
				items := make([]map[string]any, size)
				for i := range items {
					items[i] = map[string]any{"id": i, "body": strings.Repeat("b", size)}
				}
				raw := json.RawMessage(jsonText(t, map[string]any{"content": []any{textBlock(jsonText(t, items))}}))
				if shaped, _ := shapeWithDefaults(t, raw, tc.cfg); len(shaped.Raw) > len(raw) {
					t.Errorf("%d items: shaped %d bytes > upstream %d", size, len(shaped.Raw), len(raw))
				}
			}
		})
	}
}

func TestShape_markupStrippingDoesNotDependOnWhetherACutPays(t *testing.T) {
	raw := json.RawMessage(
		`{"content":[{"type":"text","text":"{\"desc\":\"<b>bold</b>\",\"title\":\"` + shortBody + `\"}"}]}`,
	)
	cfg := &config.ProjectionConfig{StripMarkup: true, TextLimits: map[string]int{"title": 5}}
	shaped, _ := shapeWithDefaults(t, raw, cfg)
	want := `{"content":[{"type":"text","text":"{\"desc\":\"bold\",\"title\":\"` + shortBody + `\"}"}]}`
	if string(shaped.Raw) != want {
		t.Fatalf("a skipped 95-char cut must not switch stripping off:\n got %s\nwant %s", shaped.Raw, want)
	}
}

const deepResultLevels = 9000

var (
	deepObjects          = strings.Repeat(`{"a":`, deepResultLevels) + "1" + strings.Repeat("}", deepResultLevels)
	deepArrays           = strings.Repeat("[", deepResultLevels) + strings.Repeat("]", deepResultLevels)
	bodyLimitWithExclude = &config.ProjectionConfig{Exclude: []string{"secret"}, TextLimits: bodyLimit.TextLimits}
)

func inTextBlock(t *testing.T, payload string) json.RawMessage {
	t.Helper()
	return json.RawMessage(jsonText(t, map[string]any{"content": []any{textBlock(payload)}}))
}

func inStructuredContent(_ *testing.T, payload string) json.RawMessage {
	return json.RawMessage(`{"content":[],"structuredContent":` + payload + `}`)
}

func TestShape_deeplyNestedResultStaysUnderAnAllocationCeiling(t *testing.T) {
	const maxAllocated = 32 << 20
	for _, tc := range []struct {
		name   string
		nested string
		cfg    *config.ProjectionConfig
		result func(*testing.T, string) json.RawMessage
	}{
		{name: "objects", nested: deepObjects, cfg: bodyLimit, result: inTextBlock},
		{name: "arrays", nested: deepArrays, cfg: bodyLimit, result: inTextBlock},
		{name: "objects with an exclude rule", nested: deepObjects, cfg: bodyLimitWithExclude, result: inTextBlock},
		{name: "arrays with an exclude rule", nested: deepArrays, cfg: bodyLimitWithExclude, result: inTextBlock},
		{name: "objects in structuredContent", nested: deepObjects, cfg: bodyLimit, result: inStructuredContent},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := tc.result(t, `{"body":"`+longBody+`","nested":`+tc.nested+`}`)
			store := newResultStore(t)

			allocated := allocatedBytes(func() {
				if _, err := Shape(ShapeParams{
					Raw:        raw,
					Projection: tc.cfg,
					Defaults:   projection.DefaultsFrom(config.DefaultConfig()),
					Writer:     store,
				}); err != nil {
					t.Fatal(err)
				}
			})

			if n := countFiles(t, store.Dir()); n != 1 {
				t.Fatalf("the body cut should store one recovery file, found %d", n)
			}
			if allocated > maxAllocated {
				t.Errorf("shaping a %d-byte result %d levels deep allocated %d MB, want under %d MB",
					len(raw), deepResultLevels, allocated>>20, maxAllocated>>20)
			}
		})
	}
}

func allocatedBytes(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}
