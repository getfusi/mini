//go:build test

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
	"github.com/getfusi/mini/internal/response"
	"github.com/getfusi/mini/internal/testutil"
	"github.com/getfusi/mini/internal/transport"
)

type stalledListConnection struct{ transport.FakeConnection }

func (*stalledListConnection) ListTools(ctx context.Context) (transport.ToolList, error) {
	<-ctx.Done()
	return transport.ToolList{}, ctx.Err()
}

func TestHintsExplainFailedCall(t *testing.T) {
	const noTool = "mini: deepwiki has no tool no_such_tool; `mini ls deepwiki` lists its tools\n"
	const needsArgs = "mini: read_wiki_structure may need arguments; `mini ls deepwiki read_wiki_structure` lists them\n"
	healthy := func() transport.Connection {
		return &transport.FakeConnection{Tools: []transport.ToolDefinition{{Name: "read_wiki_structure"}}}
	}
	badParams := &transport.RPCError{Code: -32602, Message: "Invalid params"}
	for _, tc := range []struct {
		name    string
		conn    transport.Connection
		tool    string
		callErr error
		want    string
	}{
		{name: "tool the server does not have", conn: healthy(), tool: "no_such_tool", want: noTool},
		{name: "tool the server has, called without arguments", conn: healthy(), tool: "read_wiki_structure", want: needsArgs},
		{
			name: "tool name needs shell quoting",
			conn: &transport.FakeConnection{Tools: []transport.ToolDefinition{{Name: "read&summarize"}}},
			tool: "read&summarize",
			want: "mini: read&summarize may need arguments; `mini ls deepwiki 'read&summarize'` lists them\n",
		},
		{
			name: "listing fails",
			conn: &transport.FakeConnection{Err: errors.New("boom")},
			tool: "read_wiki_structure",
			want: needsArgs,
		},
		{name: "listing stalls", conn: &stalledListConnection{}, tool: "read_wiki_structure", want: needsArgs},
		{name: "protocol error for a tool the server does not have", conn: healthy(), tool: "no_such_tool", callErr: badParams, want: noTool},
		{
			name:    "protocol error wrapped by the call path",
			conn:    healthy(),
			tool:    "no_such_tool",
			callErr: fmt.Errorf("call: %w", badParams),
			want:    noTool,
		},
		{name: "protocol error for a tool the server has", conn: healthy(), tool: "read_wiki_structure", callErr: badParams},
		{
			name:    "protocol error with another code",
			conn:    healthy(),
			tool:    "no_such_tool",
			callErr: &transport.RPCError{Code: -32603, Message: "internal"},
		},
		{
			name:    "protocol error when listing fails",
			conn:    &transport.FakeConnection{Err: errors.New("boom")},
			tool:    "no_such_tool",
			callErr: badParams,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cc := callContext{
				sc:         &config.ServerConfig{Name: "deepwiki", HandshakeTimeout: "50ms"},
				serverName: "deepwiki", toolName: tc.tool, params: map[string]any{},
			}
			start := time.Now()
			got := testutil.CaptureStderr(t, func() {
				if tc.callErr != nil {
					if isInvalidParams(tc.callErr) {
						hintRejectedTool(context.Background(), tc.conn, cc)
					}
					return
				}
				hintToolError(context.Background(), tc.conn, cc)
			})
			if got != tc.want {
				t.Errorf("stderr = %q, want %q", got, tc.want)
			}
			if elapsed := time.Since(start); elapsed > 5*time.Second {
				t.Errorf("hint took %v, want it bounded by the handshake timeout", elapsed)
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

func TestCallSendsLongNumbersUnchanged(t *testing.T) {
	const params = `{"id":9007199254740993,"nested":{"ids":[12345678901234567890]}}`
	for from, arg := range map[string]string{"argument": params, "stdin": "-"} {
		t.Run(from, func(t *testing.T) {
			setStdin(t, params)

			sent := sentByCall(t, arg)

			if !strings.Contains(string(sent), params) {
				t.Errorf("upstream got %s, want arguments %s", sent, params)
			}
		})
	}
}

func sentByCall(t *testing.T, arg string) json.RawMessage {
	t.Helper()
	configDir := t.TempDir()
	configtest.WriteServer(t, configDir, config.ServerConfig{Name: "svc", Command: "run"})
	cc, err := parseCallContext(configDir, []string{"svc", "get_item", arg})
	if err != nil {
		t.Fatal(err)
	}
	cc.clock, cc.flags = clock.System(), callFlags{raw: true}
	conn := &transport.FakeConnection{
		Responses: map[string]json.RawMessage{"tools/call": json.RawMessage(`{"content":[]}`)},
	}
	testutil.CaptureStdout(t, func() { err = callTool(t.Context(), conn, cc) })
	if err != nil {
		t.Fatal(err)
	}
	return conn.LastParams
}

func setStdin(t *testing.T, text string) {
	t.Helper()
	in, out, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	original := os.Stdin
	os.Stdin = in
	t.Cleanup(func() {
		os.Stdin = original
		_ = in.Close()
	})
	if _, err := out.WriteString(text); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestCallProjectionFlagRefusesWhatCannotBeTriedWithExit2(t *testing.T) {
	cases := map[string]struct {
		args []string
		want string
	}{
		"bad JSON":              {[]string{"--projection", `{"exclude":`}, "must be one JSON object"},
		"text after the object": {[]string{"--projection", `{}]`}, "text after the object"},
		"two objects":           {[]string{"--projection", `{} {}`}, "text after the object"},
		"null":                  {[]string{"--projection", `null`}, "not an object"},
		"array":                 {[]string{"--projection", `[]`}, "not an object"},
		"unknown key": {
			[]string{"--projection", `{"exlude":["a"]}`},
			`--projection: unknown projection option "exlude"`,
		},
		"invalid rule":     {[]string{"--projection", `{"format":"xml"}`}, "--projection: format"},
		"alias":            {[]string{"--projection", `{"alias":"x"}`}, "can't try an alias"},
		"together with -r": {[]string{"-r", "--projection", `{}`}, "can't be combined with -r"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			configDir := t.TempDir()
			configtest.WriteServer(t, configDir, config.ServerConfig{Name: "svc", Command: "run"})
			cmd := newRootCmd()
			cmd.SetOut(new(bytes.Buffer))
			cmd.SetErr(new(bytes.Buffer))
			cmd.SetArgs(append([]string{"--config", configDir, "call", "svc", "get_item"}, tc.args...))

			err := cmd.Execute()

			if err == nil || !strings.Contains(err.Error(), tc.want) || exitCodeFor(err) != 2 {
				t.Errorf("error = %v (exit %d), want exit 2 saying %q", err, exitCodeFor(err), tc.want)
			}
		})
	}
}

func TestParseCandidateRuleAcceptsOneObjectWithSurroundingWhitespace(t *testing.T) {
	rule, err := parseCandidateRule(" \n{\"exclude\":[\"body\"]}\n ")

	if err != nil || rule == nil || len(rule.Exclude) != 1 {
		t.Errorf("parseCandidateRule = %+v, %v; want the exclude rule", rule, err)
	}
}
