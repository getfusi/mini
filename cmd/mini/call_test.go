//go:build test

package main

import (
	"context"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/response"
	"github.com/getfusi/mini/internal/testutil"
	"github.com/getfusi/mini/internal/transport"
)

func TestHintToolErrorExplainsMissingTool(t *testing.T) {
	conn := &transport.FakeConnection{Tools: []transport.ToolDefinition{{Name: "read_wiki_structure"}}}
	for _, tc := range []struct {
		name string
		tool string
		want string
	}{
		{
			name: "tool the server does not have",
			tool: "no_such_tool",
			want: "mini: deepwiki has no tool no_such_tool; `mini ls deepwiki` lists its tools\n",
		},
		{
			name: "tool the server has, called without arguments",
			tool: "read_wiki_structure",
			want: "mini: read_wiki_structure may need arguments; `mini ls deepwiki read_wiki_structure` lists them\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cc := callContext{serverName: "deepwiki", toolName: tc.tool, params: map[string]any{}}
			got := testutil.CaptureStderr(t, func() {
				hintToolError(context.Background(), conn, cc)
			})
			if got != tc.want {
				t.Errorf("stderr = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestResolveCallOutput(t *testing.T) {
	cases := []struct {
		name       string
		f          callFlags
		projFormat config.ResponseFormat
		cfgFormat  config.ResponseFormat
		want       callOutput
	}{
		{name: "raw flag", f: callFlags{raw: true}, projFormat: "", cfgFormat: "", want: callOutputRaw},
		{name: "toon flag", f: callFlags{toon: true}, projFormat: "", cfgFormat: "", want: callOutputToon},
		{name: "json flag", f: callFlags{json: true}, projFormat: "", cfgFormat: "", want: callOutputJSON},
		{name: "cfg toon", f: callFlags{}, projFormat: "", cfgFormat: "toon", want: callOutputToon},
		{name: "default", f: callFlags{}, projFormat: "", cfgFormat: "", want: callOutputJSON},
		{
			name:       "raw wins over toon",
			f:          callFlags{raw: true, toon: true},
			projFormat: "",
			cfgFormat:  "",
			want:       callOutputRaw,
		},
		{
			name:       "cfg overridden by json flag",
			f:          callFlags{json: true},
			projFormat: "",
			cfgFormat:  "toon",
			want:       callOutputJSON,
		},
		{
			name:       "projection toon applies without -t flag",
			f:          callFlags{},
			projFormat: "toon",
			cfgFormat:  "",
			want:       callOutputToon,
		},
		{
			name:       "global toon overridden by exact-tool json projection",
			f:          callFlags{},
			projFormat: "json",
			cfgFormat:  "toon",
			want:       callOutputJSON,
		},
		{
			name:       "-j flag beats toon projection",
			f:          callFlags{json: true},
			projFormat: "toon",
			cfgFormat:  "",
			want:       callOutputJSON,
		},
		{
			name:       "-t flag beats json projection",
			f:          callFlags{toon: true},
			projFormat: "json",
			cfgFormat:  "toon",
			want:       callOutputToon,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := resolveCallOutput(tc.f, tc.projFormat, tc.cfgFormat)
			if got != tc.want {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestPrintCallOutputToonReturnsEncodingError(t *testing.T) {
	nested := map[string]any{"leaf": "value"}
	for i := 0; i < 1025; i++ {
		nested = map[string]any{"level": nested, "other": i}
	}

	var gotErr error
	output := testutil.CaptureStdout(t, func() {
		gotErr = printCallOutput(&response.Envelope{Data: nested}, callOutputToon)
	})
	if gotErr == nil || !strings.Contains(gotErr.Error(), "nesting depth exceeds") {
		t.Fatalf("expected TOON encoding error, got: %v", gotErr)
	}
	if len(output) != 0 {
		t.Fatalf("failed TOON encoding printed output instead of returning an error: %q", output)
	}
}

func TestParseParams_sendsAnEmptyObjectWhenNoParamsAreGiven(t *testing.T) {
	params, err := parseParams([]string{"everything", "echo"})
	if err != nil || params == nil || len(params) != 0 {
		t.Errorf(
			"parseParams without PARAMS = (%#v, %v), want an empty object, since MCP requires arguments to be one",
			params,
			err,
		)
	}
}
