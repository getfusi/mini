package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
	"github.com/getfusi/mini/internal/mcptest"
	"github.com/getfusi/mini/internal/testutil"
	"github.com/getfusi/mini/internal/transport"
)

func TestRunList(t *testing.T) {
	t.Run("no servers yet points to init", func(t *testing.T) {
		dir := t.TempDir()
		var out bytes.Buffer
		if err := runList(listParams{ConfigDir: dir, Out: &out}, nil); err != nil {
			t.Fatalf("runList: %v", err)
		}
		if !strings.Contains(out.String(), "no servers yet") || !strings.Contains(out.String(), "mini init") {
			t.Errorf("output = %q, want the empty state and a pointer to mini init", out.String())
		}
	})

	t.Run("stdio server appears with correct transport and command", func(t *testing.T) {
		dir := t.TempDir()
		configtest.WriteServer(
			t,
			dir,
			config.ServerConfig{Name: "gh", Command: "npx", Args: []string{"server-github"}, Enabled: new(false)},
		)

		var out bytes.Buffer
		if err := runList(listParams{ConfigDir: dir, Out: &out}, nil); err != nil {
			t.Fatalf("runList: %v", err)
		}
		got := out.String()
		if !strings.Contains(got, "gh") {
			t.Errorf("output missing server name 'gh': %q", got)
		}
		if !strings.Contains(got, "stdio") {
			t.Errorf("output missing transport 'stdio': %q", got)
		}
		if !strings.Contains(got, "npx") {
			t.Errorf("output missing command 'npx': %q", got)
		}
		for _, hint := range []string{"Tools: mini ls <server>", "Health details: mini status"} {
			if !strings.Contains(got, hint) {
				t.Errorf("missing next-step hint %q: %q", hint, got)
			}
		}
	})

	t.Run("http server shows url and transport", func(t *testing.T) {
		dir := t.TempDir()
		srv := mcptest.NewHTTP(t, mcptest.Upstream{})
		configtest.WriteServer(t, dir, config.ServerConfig{Name: "remote", Transport: "http", URL: srv.URL})

		var out bytes.Buffer
		if err := runList(listParams{ConfigDir: dir, Out: &out}, nil); err != nil {
			t.Fatalf("runList: %v", err)
		}
		got := out.String()
		if !strings.Contains(got, "http") {
			t.Errorf("output missing transport 'http': %q", got)
		}
		if !strings.Contains(got, srv.URL) {
			t.Errorf("output missing url: %q", got)
		}
	})

	t.Run("header row is always present", func(t *testing.T) {
		dir := t.TempDir()
		configtest.WriteServer(t, dir, config.ServerConfig{Name: "s", Command: "run", Enabled: new(false)})

		var out bytes.Buffer
		runList(listParams{ConfigDir: dir, Out: &out}, nil) //nolint:errcheck
		got := out.String()
		header := strings.SplitN(got, "\n", 2)[0]
		if fields := strings.Join(strings.Fields(header), " "); fields != "NAME TYPE STATE URL / COMMAND" {
			t.Errorf("unexpected server columns: %q", header)
		}
	})

	t.Run("server with no tools has a clear empty state", func(t *testing.T) {
		srv := mcptest.NewHTTP(t, mcptest.Upstream{})
		dir := t.TempDir()
		configtest.WriteServer(t, dir, config.ServerConfig{Name: "empty", Transport: "http", URL: srv.URL})
		var out bytes.Buffer
		if err := runList(listParams{ConfigDir: dir, Out: &out}, []string{"empty"}); err != nil {
			t.Fatalf("runList: %v", err)
		}
		if got := out.String(); got != "No tools available.\n" {
			t.Errorf("empty tool list = %q", got)
		}
	})

	t.Run("disabled tool is omitted from the tool list", func(t *testing.T) {
		dir := writeServerWithDisabledTool(t)
		var out bytes.Buffer
		if err := runList(listParams{ConfigDir: dir, Out: &out}, []string{"gh"}); err != nil {
			t.Fatalf("runList: %v", err)
		}
		got := out.String()
		if !strings.Contains(got, "list_issues") {
			t.Errorf("enabled tool missing from %q", got)
		}
		if strings.Contains(got, "delete_repo") {
			t.Errorf("disabled tool delete_repo listed: %q", got)
		}
		wantFooter := "1 tool disabled for agents (permissions in " + config.ServerPath(dir, "gh") + ")\n"
		if !strings.HasSuffix(got, wantFooter) {
			t.Errorf("output = %q, want it to end with %q", got, wantFooter)
		}
	})

	t.Run("every tool disabled still says how many are disabled", func(t *testing.T) {
		srv := mcptest.NewHTTP(t, mcptest.Upstream{Tools: []mcptest.Tool{{Name: "a"}, {Name: "b"}}})
		dir := t.TempDir()
		configtest.WriteServer(t, dir, config.ServerConfig{
			Name:      "gh",
			Transport: "http",
			URL:       srv.URL,
			Permissions: &config.PermissionsConfig{
				Tools: map[string]config.Permission{"a": "disabled", "b": "disabled"},
			},
		})
		var out bytes.Buffer
		if err := runList(listParams{ConfigDir: dir, Out: &out}, []string{"gh"}); err != nil {
			t.Fatalf("runList: %v", err)
		}
		want := "No tools available.\n2 tools disabled for agents (permissions in " + config.ServerPath(
			dir,
			"gh",
		) + ")\n"
		if out.String() != want {
			t.Errorf("output = %q, want %q", out.String(), want)
		}
	})

	t.Run(
		"under new_tools: disabled only enabled tools show, and the footer says where the rest are",
		func(t *testing.T) {
			srv := mcptest.NewHTTP(t, mcptest.Upstream{Tools: []mcptest.Tool{{Name: "a"}, {Name: "added_later"}}})
			dir := t.TempDir()
			configtest.WriteServer(t, dir, config.ServerConfig{
				Name:      "gh",
				Transport: "http",
				URL:       srv.URL,
				Permissions: &config.PermissionsConfig{
					NewTools: "disabled",
					Tools:    map[string]config.Permission{"a": "enabled"},
				},
			})
			var out bytes.Buffer
			if err := runList(listParams{ConfigDir: dir, Out: &out}, []string{"gh"}); err != nil {
				t.Fatalf("runList: %v", err)
			}
			got := out.String()
			wantFooter := "1 tool disabled for agents (permissions in " + config.ServerPath(
				dir,
				"gh",
			) + ")\n"
			if strings.Contains(got, "added_later") || !strings.HasSuffix(got, wantFooter) {
				t.Errorf("output = %q, want added_later left out and the footer %q", got, wantFooter)
			}
		},
	)

	t.Run("disabled tool detail is not found", func(t *testing.T) {
		dir := writeServerWithDisabledTool(t)
		var out bytes.Buffer
		err := runList(listParams{ConfigDir: dir, Out: &out}, []string{"gh", "delete_repo"})
		testutil.ErrorContains(t, err, `tool "delete_repo" not found`)
		if out.Len() != 0 {
			t.Errorf("output = %q, want nothing for a disabled tool", out.String())
		}
	})

	t.Run("unknown server returns error", func(t *testing.T) {
		dir := t.TempDir()
		var out bytes.Buffer
		err := runList(listParams{ConfigDir: dir, Out: &out}, []string{"nope"})
		testutil.ErrorContains(t, err, "nope")
	})
}

func writeServerWithDisabledTool(t *testing.T) string {
	t.Helper()
	srv := mcptest.NewHTTP(t, mcptest.Upstream{Tools: []mcptest.Tool{{Name: "list_issues"}, {Name: "delete_repo"}}})
	dir := t.TempDir()
	configtest.WriteServer(t, dir, config.ServerConfig{
		Name:        "gh",
		Transport:   "http",
		URL:         srv.URL,
		Permissions: &config.PermissionsConfig{Tools: map[string]config.Permission{"delete_repo": "disabled"}},
	})
	return dir
}

func TestParseArgDefs(t *testing.T) {
	t.Run("empty schema returns nil", func(t *testing.T) {
		if got := parseArgDefs(nil); got != nil {
			t.Errorf("got %v, want nil", got)
		}
	})

	t.Run("required before optional, alphabetical within tier", func(t *testing.T) {
		schema := mustMarshal(t, map[string]any{
			"type": "object",
			"properties": map[string]any{
				"beta":  map[string]any{"type": "string", "description": "second required"},
				"alpha": map[string]any{"type": "string", "description": "first required"},
				"zopt":  map[string]any{"type": "string", "description": "optional"},
			},
			"required": []string{"alpha", "beta"},
		})
		args := parseArgDefs(schema)
		if len(args) != 3 {
			t.Fatalf("got %d args, want 3", len(args))
		}
		if args[0].Name != "alpha" || !args[0].Required {
			t.Errorf("args[0] = %+v, want alpha required", args[0])
		}
		if args[1].Name != "beta" || !args[1].Required {
			t.Errorf("args[1] = %+v, want beta required", args[1])
		}
		if args[2].Name != "zopt" || args[2].Required {
			t.Errorf("args[2] = %+v, want zopt optional", args[2])
		}
	})

	t.Run("missing type defaults to any", func(t *testing.T) {
		schema := mustMarshal(t, map[string]any{
			"type":       "object",
			"properties": map[string]any{"x": map[string]any{"description": "no type field"}},
		})
		args := parseArgDefs(schema)
		if len(args) != 1 || args[0].Type != "any" {
			t.Errorf("got %+v, want type=any", args)
		}
	})
}

func TestPrintToolTable(t *testing.T) {
	tools := []transport.ToolDefinition{
		{
			Name: "notion-search", Title: json.RawMessage(`"Search Notion"`),
			Annotations: json.RawMessage(`{"readOnlyHint":true,"openWorldHint":true}`),
			Description: strings.Repeat("Long description. ", 100),
			InputSchema: json.RawMessage(`{"properties":{"query":{"type":"string"}}}`),
		},
		{Name: "notion-fetch", Description: "Full description stays in the detail view"},
	}
	var out bytes.Buffer
	if err := printToolTable(&out, tools); err != nil {
		t.Fatalf("printToolTable: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("want header and one row per tool, got %q", out.String())
	}
	for i, want := range []string{"TOOL HINTS", "notion-search read-only, open-world", "notion-fetch"} {
		if got := strings.Join(strings.Fields(lines[i]), " "); got != want {
			t.Errorf("row %d = %q, want %q", i, got, want)
		}
	}
}

func TestPrintToolDetail(t *testing.T) {
	tool := transport.ToolDefinition{
		Name:        "send_message",
		Description: "Send a message to a channel",
		InputSchema: mustMarshal(t, map[string]any{
			"type": "object",
			"properties": map[string]any{
				"channel":   map[string]any{"type": "string", "description": "Channel ID"},
				"text":      map[string]any{"type": "string", "description": "Message text"},
				"thread_ts": map[string]any{"type": "string", "description": "Thread to reply in"},
			},
			"required": []string{"channel", "text"},
		}),
	}
	var out bytes.Buffer
	if err := printToolDetail(&out, tool); err != nil {
		t.Fatalf("printToolDetail: %v", err)
	}
	got := out.String()
	if !strings.Contains(got, "send_message") {
		t.Errorf("missing tool name: %q", got)
	}
	if !strings.Contains(got, "required") {
		t.Errorf("missing required label: %q", got)
	}
	if !strings.Contains(got, "optional") {
		t.Errorf("missing optional label: %q", got)
	}
	if !strings.Contains(got, "Channel ID") {
		t.Errorf("missing arg description: %q", got)
	}
}

func mustMarshal(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
