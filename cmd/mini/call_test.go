//go:build test

package main

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/invoke"
	"github.com/getfusi/mini/internal/response"
	"github.com/getfusi/mini/internal/testutil"
)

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

func TestResolveCallProjection(t *testing.T) {
	exact := &config.ProjectionConfig{}
	wildcard := &config.ProjectionConfig{}

	t.Run("nil projections", func(t *testing.T) {
		if resolveCallProjection(&config.ServerConfig{}, "tool") != nil {
			t.Error("expected nil")
		}
	})
	t.Run("exact match", func(t *testing.T) {
		sc := &config.ServerConfig{Projections: map[string]*config.ProjectionConfig{"tool": exact}}
		if resolveCallProjection(sc, "tool") != exact {
			t.Error("expected exact match")
		}
	})
	t.Run("wildcard fallback", func(t *testing.T) {
		sc := &config.ServerConfig{Projections: map[string]*config.ProjectionConfig{"*": wildcard}}
		if resolveCallProjection(sc, "other") != wildcard {
			t.Error("expected wildcard")
		}
	})
	t.Run("exact wins over wildcard", func(t *testing.T) {
		sc := &config.ServerConfig{Projections: map[string]*config.ProjectionConfig{
			"tool": exact,
			"*":    wildcard,
		}}
		if resolveCallProjection(sc, "tool") != exact {
			t.Error("expected exact to win")
		}
	})
	t.Run("no match returns nil", func(t *testing.T) {
		sc := &config.ServerConfig{Projections: map[string]*config.ProjectionConfig{"other": exact}}
		if resolveCallProjection(sc, "tool") != nil {
			t.Error("expected nil")
		}
	})
}

func TestParseParams_sendsAnEmptyObjectWhenNoParamsAreGiven(t *testing.T) {
	params, ok := parseParams([]string{"everything", "echo"})
	if !ok || params == nil || len(params) != 0 {
		t.Errorf(
			"parseParams without PARAMS = (%#v, %v), want an empty object, since MCP requires arguments to be one",
			params,
			ok,
		)
	}
}

func TestToolRefused_handlesTheNilResultOfAFailedCall(t *testing.T) {
	if toolRefused(errors.New("http 401"), nil) {
		t.Error("a failed connection isn't the tool refusing its arguments")
	}
	if !toolRefused(fmt.Errorf("%w: bad input", invoke.ErrToolReturnedError), nil) {
		t.Error("a tool error should count as the tool refusing the call")
	}
	refused := &invoke.InvokeResult{Envelope: &response.Envelope{Error: "tool_error"}}
	if !toolRefused(nil, refused) {
		t.Error("an error envelope should count as the tool refusing the call")
	}
}
