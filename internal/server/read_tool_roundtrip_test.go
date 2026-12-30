//go:build test

package server_test

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/jq"
	"github.com/getfusi/mini/internal/server"
	"github.com/getfusi/mini/internal/testutil"
)

func TestProxy_MiniRead_ExcludedAndTruncatedPaths_WorkAsFilters(t *testing.T) {
	upstream := `{"id":1,"secret":"key-123","body":"` + longString(3000) + `","notes":"` + longString(3000) +
		`","items":[{"n":1},{"n":2},{"n":3},{"n":4},{"n":5}]}`
	cases := []struct {
		name       string
		projection map[string]any
		wantPaths  func(proxyEnvelope) []string
	}{
		{"excluded field", excludeSecret, func(env proxyEnvelope) []string { return env.Excluded }},
		{"truncated string", map[string]any{"text_limits": map[string]int{"body": 100}}, truncatedStrings},
		{"truncated array", map[string]any{"list_limits": map[string]int{"items": 2}}, truncatedArrays},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config.DefaultConfig()
			cfg.ResponseDir = t.TempDir()
			h := newProxyHarness(t, newTestServer(t, server.Params{Config: cfg}))
			h.addUpstream("svc", textResult(upstream), "get_data")
			h.setProjection("svc", "get_data", tc.projection)

			env := parseProxyEnvelope(t, h.callText("svc__get_data", nil))
			paths := tc.wantPaths(env)
			if env.File == "" || len(paths) == 0 {
				t.Fatalf("expected __mini.file and paths from the projection, got %+v", env)
			}

			rawFile := testutil.ReadFile(t, filepath.Join(cfg.ResponseDir, env.File+".json"))
			for _, path := range paths {
				want, err := jq.Eval(context.Background(), rawFile, path)
				if err != nil {
					t.Errorf("jq.Eval(%q) on raw file: %v", path, err)
					continue
				}
				if got := h.callText("read", map[string]any{"file": env.File, "filter": path}); got != want {
					t.Errorf("read(file, %q): got %q, want %q", path, got, want)
				}
			}
		})
	}
}

func TestProxy_MiniRead_PartlyCutListReportsCutIndexesAsOneWorkingFilter(t *testing.T) {
	h := newProxyHarness(t, newTestServer(t, server.Params{Config: configWithTempResponses(t)}))
	h.addUpstream(
		"svc",
		textResult(listWithLongBodies(t, longBodiesParams{Total: 12, BodyLen: 3000, LongAt: []int{3, 7}})),
		"list_items",
	)

	env := parseProxyEnvelope(t, h.callText("svc__list_items", nil))

	if len(env.Truncated) != 1 || !slices.Equal(env.Truncated[0].At, []int{3, 7}) {
		t.Fatalf("truncated = %+v, want one entry with at [3 7]", env.Truncated)
	}
	every := h.callText("read", map[string]any{"file": env.File, "filter": env.Truncated[0].Path})
	if lines := strings.Count(every, "\n") + 1; lines != 12 {
		t.Errorf("read of the [] path returned %d values, want 12", lines)
	}
	one := strings.Replace(env.Truncated[0].Path, "[]", "[7]", 1)
	if got := h.callText(
		"read",
		map[string]any{"file": env.File, "filter": one},
	); !strings.Contains(
		got,
		longString(3000),
	) {
		t.Errorf("read(%q) = %.60s..., want item 7's full body", one, got)
	}
}

func TestProxy_MiniRead_ReadTooLarge_NamesAFilterThatWorks(t *testing.T) {
	// Reading 5 MB takes seconds under -race on a busy machine, and read's time limit must not answer before the size cap.
	h := newProxyHarness(t, newTestServer(t, server.Params{
		Config: configWithTempResponses(t), Clock: clock.NewFake(),
	}))
	h.addUpstream(
		"svc",
		textResult(listWithLongBodies(t, longBodiesParams{Total: 50, BodyLen: 100_000, LongAt: allIndexes(50)})),
		"list_items",
	)
	env := parseProxyEnvelope(t, h.callText("svc__list_items", nil))

	resp := serve(t, h.srv, callTool("read", map[string]any{"file": env.File, "filter": env.Truncated[0].Path}))

	const suggestedRange = "[0:10][]"
	message := fmt.Sprint(resp["error"])
	if !strings.Contains(message, "exceeded") || !strings.Contains(message, ".items"+suggestedRange+".body") {
		t.Fatalf("read error = %.300s, want it to suggest the range %s", message, suggestedRange)
	}
	fewer := strings.Replace(env.Truncated[0].Path, "[]", suggestedRange, 1)
	bodies := h.callText("read", map[string]any{"file": env.File, "filter": fewer})
	if got := strings.Count(bodies, longString(100_000)); got != 10 {
		t.Errorf("read(%q) returned %d whole bodies, want 10", fewer, got)
	}
}

type longBodiesParams struct {
	Total   int
	BodyLen int
	LongAt  []int
}

func configWithTempResponses(t *testing.T) *config.Config {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.ResponseDir = t.TempDir()
	return cfg
}

func listWithLongBodies(t *testing.T, p longBodiesParams) string {
	t.Helper()
	items := make([]map[string]any, p.Total)
	for i := range items {
		items[i] = map[string]any{"id": i, "body": "short"}
	}
	for _, i := range p.LongAt {
		items[i]["body"] = longString(p.BodyLen)
	}
	b, err := json.Marshal(map[string]any{"items": items})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func allIndexes(n int) []int {
	out := make([]int, n)
	for i := range out {
		out[i] = i
	}
	return out
}

func truncatedStrings(env proxyEnvelope) []string {
	var out []string
	for _, tr := range env.Truncated {
		if tr.Chars > 0 {
			out = append(out, tr.Path)
		}
	}
	return out
}

func truncatedArrays(env proxyEnvelope) []string {
	var out []string
	for _, tr := range env.Truncated {
		if tr.Items > 0 {
			out = append(out, tr.Path)
		}
	}
	return out
}

func longString(n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = 'a' + byte(i%26)
	}
	return string(b)
}
