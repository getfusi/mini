//go:build test

package toolresult

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/projection"
)

func TestShape_docTextLimit(t *testing.T) {
	smallFile := strings.Repeat("z", 10000)
	bigText := strings.Repeat("x", 30000)
	longString := strings.Repeat("s", 5000)
	object := map[string]any{"id": 1, "body": longString}
	mirrored := map[string]any{"title": "t", "body": longString}
	cases := []proxyResultCase{
		{
			name:     "a 10000 character resource text comes back whole",
			upstream: map[string]any{"content": []any{resourceBlock(smallFile)}},
			want:     map[string]any{"content": []any{resourceBlock(smallFile)}},
		},
		{
			name:     "a 30000 character plain text block is cut at 25000 with a note",
			upstream: map[string]any{"content": []any{textBlock(bigText)}},
			want: map[string]any{"content": []any{
				textBlock(cutText(strings.Repeat("x", 25000), 5000)),
				trailingNotice(t, miniNotice(truncatedChars(".content[0].text | .", 5000))),
			}},
			recovered: map[string]any{".content[0].text | .": bigText},
		},
		{
			name: "text wrapped as the result of structuredContent gets the doc text limit",
			upstream: map[string]any{
				"structuredContent": map[string]any{"result": smallFile},
				"content":           []any{textBlock(smallFile)},
			},
			want: map[string]any{
				"structuredContent": map[string]any{"result": smallFile},
				"content":           []any{textBlock(smallFile)},
			},
		},
		{
			name:     "the one long field of a JSON text block gets the doc text limit",
			upstream: map[string]any{"content": []any{textBlock(jsonText(t, object))}},
			want:     map[string]any{"content": []any{textBlock(jsonText(t, object))}},
		},
		{
			name: "structuredContent's one long field and its mirror both carry the whole field",
			upstream: map[string]any{
				"structuredContent": mirrored,
				"content":           []any{textBlock(jsonText(t, mirrored))},
			},
			want: map[string]any{
				"structuredContent": mirrored,
				"content":           []any{textBlock(jsonText(t, mirrored))},
			},
		},
		{
			name:     "a long JSON field beside a long plain text block: both keep the text limit",
			upstream: map[string]any{"content": []any{textBlock(jsonText(t, object)), textBlock(longString)}},
			want: map[string]any{"content": []any{
				textBlock(jsonText(t, withMini(
					map[string]any{"id": 1, "body": cutText(strings.Repeat("s", 2000), 3000)},
					miniNotice(
						truncatedChars(".content[0].text | fromjson | .body", 3000),
						truncatedChars(".content[1].text | .", 3000),
					),
				))),
				textBlock(cutText(strings.Repeat("s", 2000), 3000)),
			}},
			recovered: map[string]any{
				".content[0].text | fromjson | .body": longString,
				".content[1].text | .":                longString,
			},
		},
		{
			name: "structuredContent and a non-mirror long text are judged as separate views",
			upstream: map[string]any{
				"structuredContent": map[string]any{"body": longString},
				"content":           []any{textBlock(longString)},
			},
			want: map[string]any{
				"structuredContent": map[string]any{"body": longString},
				"content":           []any{textBlock(longString)},
			},
		},
		{
			name:       "a text_limits rule for the wrapping field still wins",
			upstream:   map[string]any{"structuredContent": map[string]any{"result": bigText}},
			projection: &config.ProjectionConfig{TextLimits: map[string]int{"result": 100}},
			want: map[string]any{
				"structuredContent": withMini(
					map[string]any{"result": cutText(strings.Repeat("x", 100), 29900)},
					miniNotice(truncatedChars(".structuredContent | .result", 29900)),
				),
				"content": []any{
					trailingNotice(t, miniNotice(truncatedChars(".structuredContent | .result", 29900))),
				},
			},
			recovered: map[string]any{".structuredContent | .result": bigText},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) { runProxyResultCase(t, tc) })
	}
}

func TestShape_aShortNoteBesideALongFileLeavesTheFileWhole(t *testing.T) {
	file := strings.Repeat("z", 10000)
	note := textBlock(strings.Repeat("n", 81))
	runProxyResultCase(t, proxyResultCase{
		name:     "note and file",
		upstream: map[string]any{"content": []any{note, resourceBlock(file)}},
		want:     map[string]any{"content": []any{note, resourceBlock(file)}},
	})
}

func TestShape_severalTextBlocksKeepTheTextLimit(t *testing.T) {
	blocks := make([]any, 4)
	for i := range blocks {
		blocks[i] = textBlock(strings.Repeat("x", 30000))
	}
	raw, err := json.Marshal(map[string]any{"content": blocks})
	if err != nil {
		t.Fatal(err)
	}

	shaped, err := Shape(ShapeParams{
		Raw: raw, Defaults: projection.DefaultsFrom(config.DefaultConfig()), Writer: &recordingWriter{},
	})
	if err != nil {
		t.Fatal(err)
	}

	var got struct{ Content []struct{ Text string } }
	if err := json.Unmarshal(shaped.Raw, &got); err != nil {
		t.Fatal(err)
	}
	for i, b := range got.Content[:4] {
		if want := cutText(strings.Repeat("x", 2000), 28000); b.Text != want {
			t.Errorf("block %d has %d characters, want 2000 and the mark", i, len(b.Text))
		}
	}
}
