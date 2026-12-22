//go:build test

package server_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/getfusi/mini/internal/clock"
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

func TestRead_AFilterThatNeverEnds_IsStoppedAndAsksForASimplerOne(t *testing.T) {
	cfg := configWithTempResponses(t)
	testutil.WriteFile(t, filepath.Join(cfg.ResponseDir, "1750466675123.json"), `{"ok":true}`)
	fc := clock.NewFake()
	srv := newTestServer(t, server.Params{Config: cfg, Clock: fc})
	var resp map[string]any
	read := testutil.RunInBackground(func() error {
		resp = serve(t, srv, callTool("read", map[string]any{"file": "1750466675123", "filter": "def f: f; f"}))
		return nil
	})
	if err := fc.BlockUntilContext(t.Context(), responseCleanupTimer+1); err != nil {
		t.Fatal("the filter never got a time limit:", err)
	}

	fc.Advance(5 * time.Second)

	testutil.WaitForReceive(t, read, "read to stop the filter")
	if text, _ := json.Marshal(resp); !rejected(resp) || !strings.Contains(string(text), "use a simpler filter") {
		t.Errorf("read = %s, want an error that asks for a simpler filter", text)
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

func serverWithResponseDir(t *testing.T) (*proxyHarness, string) {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.ResponseDir = t.TempDir()
	return newProxyHarness(t, newTestServer(t, server.Params{Config: cfg})), cfg.ResponseDir
}

func TestRead_RejectsSymlinkEscape(t *testing.T) {
	h, storeDir := serverWithResponseDir(t)
	secretFile := filepath.Join(t.TempDir(), "secret.json")
	testutil.WriteFile(t, secretFile, `{"secret":"sensitive-data"}`)
	if err := os.Symlink(secretFile, filepath.Join(storeDir, "1750466675123.json")); err != nil {
		t.Fatalf("create symlink: %v", err)
	}

	resp := serve(t, h.srv, callTool("read", map[string]any{"file": "1750466675123"}))

	text, _ := json.Marshal(resp)
	if !rejected(resp) || !strings.Contains(string(text), "mini response directory") {
		t.Errorf("read through a symlink out of the store: got %s, want a path confinement error", text)
	}
}

func TestRead_SymlinkWithinStore_Allowed(t *testing.T) {
	h, storeDir := serverWithResponseDir(t)
	realFile := filepath.Join(storeDir, "1750466675123.json")
	testutil.WriteFile(t, realFile, `{"ok":true}`)
	if err := os.Symlink(realFile, filepath.Join(storeDir, "1750466675124.json")); err != nil {
		t.Fatalf("create symlink: %v", err)
	}

	if text := h.callText("read", map[string]any{"file": "1750466675124"}); text != `{"ok":true}` {
		t.Errorf("read through an in-store symlink = %s, want the linked response", text)
	}
}

func TestRead_AcceptsAKeyWithItsJSONExtension(t *testing.T) {
	h, storeDir := serverWithResponseDir(t)
	testutil.WriteFile(t, filepath.Join(storeDir, "1750466675123.json"), `{"ok":true}`)

	if text := h.callText("read", map[string]any{"file": "1750466675123.json"}); text != `{"ok":true}` {
		t.Errorf("read of a key with .json = %s, want the stored response", text)
	}
}

func TestRead_RejectsAFileNameThatIsNotAKey(t *testing.T) {
	h, storeDir := serverWithResponseDir(t)
	testutil.WriteFile(t, filepath.Join(storeDir, "notes.json"), `{"private":"notes"}`)

	for _, file := range []string{"notes", "notes.json"} {
		resp := serve(t, h.srv, callTool("read", map[string]any{"file": file}))
		if text, _ := json.Marshal(resp); !rejected(resp) || strings.Contains(string(text), "private") {
			t.Errorf("read(%q) = %s, want it refused as not a response key", file, text)
		}
	}
}

func TestRead_WithoutAFilterKeepsLargeIntegersExact(t *testing.T) {
	h, storeDir := serverWithResponseDir(t)
	testutil.WriteFile(t, filepath.Join(storeDir, "1750466675123.json"),
		`{"id":1234567890123456789,"body":"`+strings.Repeat("x", 50_000)+`"}`)

	text := h.callText("read", map[string]any{"file": "1750466675123"})

	var capped struct {
		ID   json.Number    `json:"id"`
		Mini map[string]any `json:"__mini"`
	}
	if err := json.Unmarshal([]byte(text), &capped); err != nil || capped.Mini == nil {
		t.Fatalf("read should have capped the long body: %v\n%.300s", err, text)
	}
	if capped.ID != "1234567890123456789" {
		t.Errorf("read returned id %s, want 1234567890123456789 exactly", capped.ID)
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

func TestProxy_MiniRead_WithoutAFilterReportsAListsCutsAsOneEntry(t *testing.T) {
	h := newProxyHarness(t, newTestServer(t, server.Params{Config: configWithTempResponses(t)}))
	items := `[{"body":"` + longString(3000) + `"},{"body":"short"},{"body":"` + longString(3000) + `"}]`
	structured := `{"items":` + items + `}`
	h.addUpstream("svc", textResultWithStructured(structured), "list_items")
	resp := serve(t, h.srv, callTool("svc__list_items", nil))
	file := structuredNoticeFile(t, resp)

	got := parseProxyEnvelope(t, h.callText("read", map[string]any{"file": file}))

	if len(got.Truncated) != 1 || got.Truncated[0].Path != ".structuredContent.items[].body" ||
		!slices.Equal(got.Truncated[0].At, []int{0, 2}) {
		t.Errorf("truncated = %+v, want one .items[].body entry with at [0 2]", got.Truncated)
	}
}

func textResultWithStructured(structured string) string {
	b, _ := json.Marshal(map[string]any{
		"content":           []map[string]any{{"type": "text", "text": "done"}},
		"structuredContent": json.RawMessage(structured),
	})
	return string(b)
}

func structuredNoticeFile(t *testing.T, resp map[string]any) string {
	t.Helper()
	result, _ := resp["result"].(map[string]any)
	structured, _ := result["structuredContent"].(map[string]any)
	notice, _ := structured["__mini"].(map[string]any)
	file, _ := notice["file"].(string)
	if file == "" {
		t.Fatalf("no __mini.file in structuredContent: %v", resp)
	}
	return file
}
