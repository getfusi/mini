//go:build integration

package integration_test

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestIntegrationPrompts_ProxyServesTuneServerWithoutAnyUpstream(t *testing.T) {
	t.Parallel()
	c := startProxyServer(t, t.TempDir())

	var initialized struct {
		Capabilities map[string]json.RawMessage `json:"capabilities"`
	}
	mustDecode(t, c.mustCall("initialize", map[string]any{
		"protocolVersion": "2024-11-05",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "test", "version": "0"},
	}), &initialized)
	if _, ok := initialized.Capabilities["prompts"]; !ok {
		t.Errorf("initialize capabilities = %v, want prompts", initialized.Capabilities)
	}

	var list struct {
		Prompts []struct{ Name string } `json:"prompts"`
	}
	mustDecode(t, c.mustCall("prompts/list", map[string]any{}), &list)
	if len(list.Prompts) != 1 || list.Prompts[0].Name != "tune-server" {
		t.Fatalf("prompts/list = %+v, want tune-server", list.Prompts)
	}

	var got struct {
		Messages []struct {
			Content struct{ Text string } `json:"content"`
		} `json:"messages"`
	}
	mustDecode(t, c.mustCall("prompts/get", map[string]any{
		"name": "tune-server", "arguments": map[string]string{"server": "linear"},
	}), &got)
	if len(got.Messages) != 1 || !strings.Contains(got.Messages[0].Content.Text, "`linear`") {
		t.Errorf("prompts/get = %+v, want one message naming linear", got.Messages)
	}
}

func mustDecode(t *testing.T, raw json.RawMessage, into any) {
	t.Helper()
	if err := json.Unmarshal(raw, into); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
}
