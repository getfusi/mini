//go:build test

package server_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/server"
	"github.com/getfusi/mini/internal/transport"
)

const miniInputJSON = `{"type":"object","properties":{"projection":{"type":"string","enum":["default","raw"]}},"additionalProperties":false}`

func TestProxySchema_InputSchema(t *testing.T) {
	cases := []struct {
		name     string
		upstream string
		want     string
	}{
		{
			"required fields gain __mini",
			`{"type":"object","properties":{"id":{"type":"string"}},"required":["id"]}`,
			`{"type":"object","properties":{"id":{"type":"string"},"__mini":MINI},"required":["id"]}`,
		},
		{
			"closed object gains __mini",
			`{"type":"object","properties":{"limit":{"type":"integer"}},"additionalProperties":false}`,
			`{"type":"object","properties":{"limit":{"type":"integer"},"__mini":MINI},"additionalProperties":false}`,
		},
		{
			"no type becomes object",
			`{"properties":{"limit":{"type":"integer"}}}`,
			`{"type":"object","properties":{"limit":{"type":"integer"},"__mini":MINI}}`,
		},
		{"object without properties gets them", `{"type":"object"}`, `{"type":"object","properties":{"__mini":MINI}}`},
		{
			"upstream __mini property is replaced",
			`{"type":"object","properties":{"__mini":{"type":"string"}}}`,
			`{"type":"object","properties":{"__mini":MINI}}`,
		},
		{
			"upstream $id kept",
			`{"type":"object","$id":"https://example.com/schemas/get-item"}`,
			`{"type":"object","$id":"https://example.com/schemas/get-item","properties":{"__mini":MINI}}`,
		},
		{
			"$ref in a property kept beside $defs",
			`{"type":"object","properties":{"filter":{"$ref":"#/$defs/Filter"}},"$defs":{"Filter":{"type":"string"}}}`,
			`{"type":"object","properties":{"filter":{"$ref":"#/$defs/Filter"},"__mini":MINI},"$defs":{"Filter":{"type":"string"}}}`,
		},
		{
			"closed $ref root unchanged",
			`{"$ref":"#/$defs/Input","$defs":{"Input":{"type":"object","properties":{"id":{"type":"string"}},"additionalProperties":false}}}`,
			`{"$ref":"#/$defs/Input","$defs":{"Input":{"type":"object","properties":{"id":{"type":"string"}},"additionalProperties":false}}}`,
		},
		{
			"oneOf root unchanged",
			`{"oneOf":[{"type":"object","properties":{"id":{"type":"string"}}},{"type":"object","properties":{"name":{"type":"string"}}}]}`,
			`{"oneOf":[{"type":"object","properties":{"id":{"type":"string"}}},{"type":"object","properties":{"name":{"type":"string"}}}]}`,
		},
		{
			"array root unchanged",
			`{"type":"array","items":{"type":"string"}}`,
			`{"type":"array","items":{"type":"string"}}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := newTestServer(t, server.Params{})
			defer srv.Close()
			conn := &transport.FakeConnection{
				Tools: []transport.ToolDefinition{
					{Name: "tool", Description: "desc", InputSchema: json.RawMessage(tc.upstream)},
				},
				Responses: make(map[string]json.RawMessage),
			}
			addProxyConn(addProxyConnParams{T: t, Server: srv, Name: "svc", Connection: conn})

			tool := findTool(toolsList(t, srv), "svc__tool")
			if tool == nil {
				t.Fatal("svc__tool not found")
			}
			assertInputSchema(t, tool, tc.want)
		})
	}
}

func assertInputSchema(t *testing.T, tool map[string]any, want string) {
	t.Helper()
	var wantValue any
	if err := json.Unmarshal([]byte(strings.ReplaceAll(want, "MINI", miniInputJSON)), &wantValue); err != nil {
		t.Fatal(err)
	}
	assertDeepEqual(t, tool["inputSchema"], wantValue)
}

func TestProxySchema_InputControlEnumOffersDefaultAndRaw(t *testing.T) {
	srv := newTestServer(t, server.Params{})
	defer srv.Close()
	addProxyConn(addProxyConnParams{T: t, Server: srv, Name: "svc", Connection: fakeConn("noop")})

	tool := findTool(toolsList(t, srv), "svc__noop")
	inSchema := tool["inputSchema"].(map[string]any)
	props := inSchema["properties"].(map[string]any)
	mini := props["__mini"].(map[string]any)
	miniProps := mini["properties"].(map[string]any)
	projection := miniProps["projection"].(map[string]any)
	enum := toStringSlice(projection["enum"])
	if len(enum) != 2 || enum[0] != "default" || enum[1] != "raw" {
		t.Errorf("expected __mini.projection enum [default raw], got: %v", enum)
	}
	if additional, _ := mini["additionalProperties"].(bool); additional {
		t.Error("expected __mini to reject additional properties")
	}
}

func TestProxySchema_ToolsListAdvertisesTheRewrittenOutputSchema(t *testing.T) {
	srv := newTestServer(t, server.Params{})
	defer srv.Close()
	conn := &transport.FakeConnection{
		Tools: []transport.ToolDefinition{{
			Name:         "tool",
			InputSchema:  json.RawMessage(`{"type":"object"}`),
			OutputSchema: json.RawMessage(`{"type":"object","properties":{"id":{"type":"string"}},"required":["id"]}`),
		}},
		Responses: make(map[string]json.RawMessage),
	}
	addProxyConn(addProxyConnParams{T: t, Server: srv, Name: "svc", Connection: conn})

	schema, _ := findTool(toolsList(t, srv), "svc__tool")["outputSchema"].(map[string]any)
	properties, _ := schema["properties"].(map[string]any)
	if _, required := schema["required"]; required || properties["__mini"] == nil {
		t.Errorf("tools/list must advertise the schema without required and with __mini, got %v", schema)
	}
}

func TestProxySchema_NullUpstreamSchemaDoesNotPanic(t *testing.T) {
	srv := newTestServer(t, server.Params{})
	defer srv.Close()
	conn := &transport.FakeConnection{
		Tools: []transport.ToolDefinition{
			{Name: "null_input", Description: "desc", InputSchema: json.RawMessage(`null`)},
			{
				Name:         "null_output",
				Description:  "desc",
				InputSchema:  json.RawMessage(`{"type":"object"}`),
				OutputSchema: json.RawMessage(`null`),
			},
		},
		Responses: make(map[string]json.RawMessage),
	}
	addProxyConn(addProxyConnParams{T: t, Server: srv, Name: "svc", Connection: conn})

	tools := toolsList(t, srv)
	if findTool(tools, "svc__null_input") == nil {
		t.Error("svc__null_input should appear in tools/list despite null inputSchema")
	}
	if findTool(tools, "svc__null_output") == nil {
		t.Error("svc__null_output should appear in tools/list despite null outputSchema")
	}
}

func toStringSlice(v any) []string {
	arr, _ := v.([]any)
	out := make([]string, len(arr))
	for i, e := range arr {
		out[i], _ = e.(string)
	}
	return out
}

func pdfCardConn() *transport.FakeConnection {
	return &transport.FakeConnection{
		Tools: []transport.ToolDefinition{
			{
				Name:        "display_pdf",
				Description: "desc for display_pdf",
				InputSchema: json.RawMessage(`{"type":"object"}`),
				Meta: json.RawMessage(`{"ui":{"resourceUri":"ui://pdf/viewer.html","visibility":["model","app"]},` +
					`"ui/resourceUri":"ui://pdf/viewer.html","other":1}`),
			},
			{
				Name:        "read_pdf_bytes",
				Description: "desc for read_pdf_bytes",
				InputSchema: json.RawMessage(`{"type":"object"}`),
				Meta:        json.RawMessage(`{"ui":{"visibility":["app"]}}`),
			},
			{
				Name:        "plain",
				Description: "desc for plain",
				InputSchema: json.RawMessage(`{"type":"object"}`),
			},
		},
		Responses: map[string]json.RawMessage{
			"tools/call": json.RawMessage(`{"content":[{"type":"text","text":"pdf bytes"}]}`),
		},
	}
}

func TestAppCards_ToolsListHidesCardDeclarations(t *testing.T) {
	srv := newTestServer(t, server.Params{})
	defer srv.Close()
	addProxyConn(addProxyConnParams{T: t, Server: srv, Name: "pdf", Connection: pdfCardConn()})

	tools := toolsList(t, srv)

	display := findTool(tools, "pdf__display_pdf")
	if display == nil {
		t.Fatal("pdf__display_pdf should stay listed: it has model visibility")
	}
	assertDeepEqual(t, display["_meta"], map[string]any{
		"ui":    map[string]any{"visibility": []any{"model", "app"}},
		"other": 1,
	})

	if findTool(tools, "pdf__read_pdf_bytes") != nil {
		t.Error("pdf__read_pdf_bytes is app-only card traffic and should not be listed")
	}

	plain := findTool(tools, "pdf__plain")
	if plain == nil {
		t.Fatal("pdf__plain should be listed")
	}
	if plain["_meta"] != nil {
		t.Errorf("pdf__plain has no _meta upstream, got %v", plain["_meta"])
	}
}

func TestAppCards_CallToCardOnlyToolIsUnchanged(t *testing.T) {
	srv := newTestServer(t, server.Params{})
	defer srv.Close()
	addProxyConn(addProxyConnParams{T: t, Server: srv, Name: "pdf", Connection: pdfCardConn()})

	resp := serve(t, srv, callTool("pdf__read_pdf_bytes", map[string]any{}))
	if text := toolResultText(t, resp); text != "pdf bytes" {
		t.Errorf("call to card-only tool: got %q, want %q", text, "pdf bytes")
	}
}

func TestAppCards_DeclarationRemovalAndHiding(t *testing.T) {
	cases := []struct {
		name       string
		meta       string
		wantListed bool
		wantMeta   any
	}{
		{
			name:       "openai/outputTemplate removed, other keys kept",
			meta:       `{"openai/outputTemplate":"ui://x","keep":true}`,
			wantListed: true,
			wantMeta:   map[string]any{"keep": true},
		},
		{
			name:       "openai/visibility private hides the tool",
			meta:       `{"openai/visibility":"private"}`,
			wantListed: false,
			wantMeta:   nil,
		},
		{
			name:       "openai/visibility public keeps the tool",
			meta:       `{"openai/visibility":"public"}`,
			wantListed: true,
			wantMeta:   map[string]any{"openai/visibility": "public"},
		},
		{
			name:       "ui emptied by removal drops _meta",
			meta:       `{"ui":{"resourceUri":"ui://x"}}`,
			wantListed: true,
			wantMeta:   nil,
		},
		{
			name:       "ui without visibility stays listed and loses its resourceUri",
			meta:       `{"ui":{"resourceUri":"ui://x","csp":{}}}`,
			wantListed: true,
			wantMeta:   map[string]any{"ui": map[string]any{"csp": map[string]any{}}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := newTestServer(t, server.Params{})
			defer srv.Close()
			conn := &transport.FakeConnection{
				Tools: []transport.ToolDefinition{{
					Name:        "tool",
					Description: "desc",
					InputSchema: json.RawMessage(`{"type":"object"}`),
					Meta:        json.RawMessage(tc.meta),
				}},
				Responses: make(map[string]json.RawMessage),
			}
			addProxyConn(addProxyConnParams{T: t, Server: srv, Name: "svc", Connection: conn})

			tool := findTool(toolsList(t, srv), "svc__tool")
			if !tc.wantListed {
				if tool != nil {
					t.Fatalf("svc__tool should be hidden, got listed with _meta %v", tool["_meta"])
				}
				return
			}
			if tool == nil {
				t.Fatal("svc__tool should be listed")
			}
			assertDeepEqual(t, tool["_meta"], tc.wantMeta)
		})
	}
}
