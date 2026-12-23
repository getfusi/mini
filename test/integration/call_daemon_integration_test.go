//go:build integration

package integration_test

import (
	"encoding/json"
	"testing"
)

func TestIntegrationCLICall_runningMiniMatchesDirect(t *testing.T) {
	cfg := shortConfigDir(t)
	fixtures := mockFixtureDir(
		t,
		map[string]string{
			"get_item":  `{"id":9007199254740993,"body":"hidden"}`,
			"fail_tool": `{"__mcp_error":"failed"}`,
		},
	)
	writeFakeServer(t, cfg, fakeServerParams{ServerName: "svc", Fixtures: fixtures})
	startDaemon(t, cfg)
	for _, args := range [][]string{
		{"call", "svc", "get_item"},
		{"call", "svc", "get_item", "--raw"},
		{"call", "svc", "get_item", "--projection", `{"exclude":["body"]}`},
		{"call", "svc", "fail_tool"},
		{"call", "svc", "unknown"},
	} {
		assertSharedCallMatchesDirect(t, cfg, args)
	}
}

func assertSharedCallMatchesDirect(t *testing.T, cfg string, args []string) {
	t.Helper()
	out, stderr, code := runCLI(t, cfg, args...)
	directArgs := append(append([]string{}, args...), "--direct")
	wantOut, wantErr, wantCode := runCLI(t, cfg, directArgs...)
	if normalizeCallFile(out) != normalizeCallFile(wantOut) || stderr != wantErr || code != wantCode {
		t.Fatalf("%v: shared (%s,%s,%d), direct (%s,%s,%d)", args, out, stderr, code, wantOut, wantErr, wantCode)
	}
}

func normalizeCallFile(out string) string {
	var value map[string]json.RawMessage
	if json.Unmarshal([]byte(out), &value) != nil {
		return out
	}
	if file, ok := value["file"]; ok && len(file) > 0 && string(file) != "null" {
		value["file"] = json.RawMessage(`"stored"`)
	}
	raw, _ := json.Marshal(value)
	return string(raw)
}
