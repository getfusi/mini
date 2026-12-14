//go:build test

package server_test

import (
	"encoding/json"
	"testing"

	"github.com/getfusi/mini/internal/server"
	"github.com/getfusi/mini/internal/transport"
)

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
