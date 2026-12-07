//go:build test

package server_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/server"
	"github.com/getfusi/mini/internal/testutil"
)

func storedResponseWithoutSecret(t *testing.T, payload string) (*proxyHarness, string) {
	t.Helper()
	h := newProxyHarness(t, newTestServer(t, server.Params{}))
	h.addUpstream("svc", textResult(payload), "get_item")
	h.setProjection("svc", "get_item", excludeSecret)
	text := h.callText("svc__get_item", nil)
	file := parseProxyEnvelope(t, text).File
	if file == "" {
		t.Fatalf("expected __mini.file after excluding secret, got: %s", text)
	}
	return h, file
}

func rejected(resp map[string]any) bool {
	result, _ := resp["result"].(map[string]any)
	return resp["error"] != nil || result["isError"] == true
}

func TestProxy_MiniRead_ReadsFile(t *testing.T) {
	h, file := storedResponseWithoutSecret(t, `{"id":1,"secret":"hidden`+bulk+`"}`)

	text := h.callText("read", map[string]any{"file": file})

	if !json.Valid([]byte(text)) || !strings.Contains(text, "hidden") {
		t.Errorf("read should return the stored upstream response as JSON, excluded value included: %s", text)
	}
}

func TestProxy_MiniRead_WithFilter(t *testing.T) {
	h, file := storedResponseWithoutSecret(t, `{"id":99,"name":"widget","secret":"`+bulk+`"}`)

	text := h.callText("read", map[string]any{"file": file, "filter": ".content[0].text | fromjson | .name"})

	if text != `"widget"` {
		t.Errorf("filter .content[0].text | fromjson | .name: expected %q, got %q", `"widget"`, text)
	}
}

func TestProxy_MiniRead_InvalidFilterReturnsError(t *testing.T) {
	h, file := storedResponseWithoutSecret(t, `{"id":1,"secret":"`+bulk+`"}`)

	resp := serve(t, h.srv, callTool("read", map[string]any{"file": file, "filter": "!!!invalid_jq!!!"}))

	if !rejected(resp) {
		t.Errorf("expected error for invalid jq filter, got: %v", resp)
	}
}

func TestProxy_MiniRead_FilenameOnly(t *testing.T) {
	h, file := storedResponseWithoutSecret(t, `{"id":5,"secret":"`+bulk+`"}`)

	if strings.ContainsAny(file, "/\\") || strings.HasSuffix(file, ".json") {
		t.Errorf("__mini.file should be a bare key with no path or extension, got: %s", file)
	}
	if text := h.callText("read", map[string]any{"file": file}); !json.Valid([]byte(text)) || text == "" {
		t.Errorf("read content via bare key should be JSON: %s", text)
	}
}

func TestProxy_MiniRead_RejectsPathTraversal(t *testing.T) {
	srv := newTestServer(t, server.Params{})

	for _, path := range []string{"../../etc/passwd", "../secrets.json", "../../etc/shadow.json"} {
		if resp := serve(t, srv, callTool("read", map[string]any{"file": path})); !rejected(resp) {
			t.Errorf("path %q: expected error for traversal attempt, got: %v", path, resp)
		}
	}
}

func TestProxy_MiniRead_FileNotFound(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.ResponseDir = filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(t.TempDir(), cfg.ResponseDir); err != nil {
		t.Fatal(err)
	}
	srv := newTestServer(t, server.Params{Config: cfg})

	resp := serve(t, srv, callTool("read", map[string]any{"file": "9999999999999"}))

	if !rejected(resp) {
		t.Fatalf("expected error for non-existent file, got: %v", resp)
	}
	text, _ := json.Marshal(resp)
	if !strings.Contains(string(text), "response file not found; call the tool again") {
		t.Errorf("error should tell the agent to call the tool again, got: %s", text)
	}
	if strings.Contains(string(text), cfg.ResponseDir) {
		t.Errorf("error message must not expose store path, got: %s", text)
	}
}

func TestProxy_MiniRead_RequiresPath(t *testing.T) {
	srv := newTestServer(t, server.Params{})

	if resp := serve(t, srv, callTool("read", map[string]any{})); !rejected(resp) {
		t.Errorf("expected error when path is empty, got: %v", resp)
	}
}

func TestProxy_UnknownTool_ReturnsError(t *testing.T) {
	srv := newTestServer(t, server.Params{})

	if resp := serve(t, srv, callTool("nonexistent__tool", map[string]any{})); !rejected(resp) {
		t.Errorf("expected error for unknown proxy tool, got: %v", resp)
	}
}

func TestProxy_NoDoubleUnderscore_ReturnsError(t *testing.T) {
	srv := newTestServer(t, server.Params{})

	if resp := serve(t, srv, callTool("notaproxytool", map[string]any{})); !rejected(resp) {
		t.Errorf("expected error for malformed proxy tool name, got: %v", resp)
	}
}

func TestProxy_MiniRead_RecoversExcludedFieldFromToonNotice(t *testing.T) {
	h := newProxyHarness(t, newProxyToonServer(t, nil))
	h.addUpstream("svc", textResult(`{"id":1,"secret":"`+bulk+`"}`), "get_user")
	h.setProjection("svc", "get_user", excludeSecret)

	texts := contentTexts(h.call("svc__get_user", nil))

	match := regexp.MustCompile(`\n  file: "(\d+)"\n`).FindStringSubmatch(strings.Join(texts, "\n"))
	if match == nil {
		t.Fatalf("TOON notice has no quoted file key: %q", texts)
	}
	const path = ".content[0].text | fromjson | .secret"
	if recovered := h.callText("read", map[string]any{"file": match[1], "filter": path}); recovered != `"`+bulk+`"` {
		t.Errorf("read(%q) = %q, want the excluded value", path, recovered)
	}
}

func TestRead_RejectsSymlinkEscape(t *testing.T) {
	outsideDir := t.TempDir()
	secretFile := filepath.Join(outsideDir, "secret.txt")
	testutil.WriteFile(t, secretFile, "sensitive-data")

	storeDir := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.ResponseDir = storeDir
	srv := newTestServer(t, server.Params{Config: cfg})

	symlinkPath := filepath.Join(storeDir, "escape.json")
	if err := os.Symlink(secretFile, symlinkPath); err != nil {
		t.Fatalf("create symlink: %v", err)
	}

	resp := serve(t, srv, callTool("read", map[string]any{"file": filepath.Base(symlinkPath)}))

	if rpcErr := resp["error"]; rpcErr != nil {
		errMap, ok := rpcErr.(map[string]any)
		if !ok {
			t.Fatalf("unexpected error shape: %v", rpcErr)
		}
		msg := errMap["message"].(string)
		if !strings.Contains(msg, "mini response directory") {
			t.Errorf("expected path confinement error, got: %s", msg)
		}
		return
	}

	result, ok := resp["result"].(map[string]any)
	if !ok {
		t.Fatalf("no result or error in response: %v", resp)
	}
	if result["isError"] == true {
		return
	}

	content := result["content"].([]any)[0].(map[string]any)["text"].(string)
	if strings.Contains(content, "sensitive-data") {
		t.Errorf("SECURITY: symlink escape succeeded — read returned secret file contents")
	} else {
		t.Errorf("symlink read returned unexpected content (no secret but also no error): %s", content)
	}
}

func TestRead_SymlinkWithinStore_Allowed(t *testing.T) {
	storeDir := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.ResponseDir = storeDir
	srv := newTestServer(t, server.Params{Config: cfg})

	realFile := filepath.Join(storeDir, "real.json")
	testutil.WriteFile(t, realFile, `{"ok":true}`)
	symlinkPath := filepath.Join(storeDir, "link.json")
	if err := os.Symlink(realFile, symlinkPath); err != nil {
		t.Fatalf("create symlink: %v", err)
	}

	resp := serve(t, srv, callTool("read", map[string]any{"file": filepath.Base(symlinkPath)}))
	if rpcErr := resp["error"]; rpcErr != nil {
		t.Fatalf("unexpected RPC error for in-store symlink: %v", rpcErr)
	}
	result, ok := resp["result"].(map[string]any)
	if !ok || result["isError"] == true {
		t.Errorf("expected successful read for in-store symlink, got: %v", resp)
	}
}

func TestRead_DotDotTraversalStillBlocked(t *testing.T) {
	storeDir := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.ResponseDir = storeDir
	srv := newTestServer(t, server.Params{Config: cfg})

	resp := serve(t, srv, callTool("read", map[string]any{"file": "../escape.json"}))
	if rpcErr := resp["error"]; rpcErr != nil {
		return
	}
	result, ok := resp["result"].(map[string]any)
	if !ok || result["isError"] == true {
		return
	}
	t.Errorf("path traversal via '..' was not blocked: %v", resp)
}

func TestProxy_MiniRead_WithoutAFilterCapsAHugeResponseLikeAnyOther(t *testing.T) {
	huge := strings.Repeat("x", 50_000)
	h, file := storedResponseWithoutSecret(t, `{"id":1,"secret":"s","body":"`+huge+`"}`)

	text := h.callText("read", map[string]any{"file": file})

	if len(text) > 10_000 {
		t.Fatalf("read without a filter returned %d chars, want it capped like a normal response", len(text))
	}
	var capped struct {
		Mini struct {
			File      string `json:"file"`
			Truncated []struct {
				Path string `json:"path"`
			} `json:"truncated"`
		} `json:"__mini"`
	}
	if err := json.Unmarshal([]byte(text), &capped); err != nil {
		t.Fatalf("capped read is not JSON: %v\n%.300s", err, text)
	}
	if capped.Mini.File != file || len(capped.Mini.Truncated) == 0 {
		t.Fatalf("__mini = %+v, want the same file and what was cut", capped.Mini)
	}
	full := h.callText("read", map[string]any{"file": file, "filter": capped.Mini.Truncated[0].Path})
	if !strings.Contains(full, huge) {
		t.Errorf("filter %q from the notice didn't read back the cut value", capped.Mini.Truncated[0].Path)
	}
}
