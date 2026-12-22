//go:build integration

package integration_test

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
	"github.com/getfusi/mini/internal/testutil"
)

// callSetup creates a temp config dir with a fakemcp server loaded with the given fixtures.
func callSetup(t *testing.T, fixtures map[string]string) string {
	t.Helper()
	cfg := t.TempDir()
	dir := mockFixtureDir(t, fixtures)
	writeFakeServer(t, cfg, fakeServerParams{ServerName: "svc", Fixtures: dir})
	return cfg
}

func TestIntegrationCLICall_BasicInvocation(t *testing.T) {
	t.Parallel()
	cfg := callSetup(t, map[string]string{
		"get_item": `{"id":42,"name":"widget"}`,
	})
	stdout, _, code := runCLI(t, cfg, "call", "svc", "get_item")
	if code != 0 {
		t.Fatalf("expected exit 0, got %d", code)
	}
	var env struct {
		Error string `json:"error"`
		Data  any    `json:"data"`
	}
	if err := json.Unmarshal([]byte(stdout), &env); err != nil {
		t.Fatalf("stdout is not valid JSON: %v\nstdout: %s", err, stdout)
	}
	if env.Error != "" {
		t.Errorf("expected no error in envelope, got %q", env.Error)
	}
	if env.Data == nil {
		t.Errorf("expected data in envelope")
	}
}

func TestIntegrationCLICall_WithParams(t *testing.T) {
	t.Parallel()
	cfg := callSetup(t, map[string]string{
		"get_item": `{"id":1,"name":"thing"}`,
	})
	stdout, _, code := runCLI(t, cfg, "call", "svc", "get_item", `{"id":1}`)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d", code)
	}
	if !strings.Contains(stdout, `"data"`) {
		t.Errorf("expected envelope JSON with data field, got: %s", stdout)
	}
}

func TestIntegrationCLICall_RawMode(t *testing.T) {
	t.Parallel()
	cfg := callSetup(t, map[string]string{
		"get_item": `{"id":42,"secret":"visible"}`,
	})
	stdout, _, code := runCLI(t, cfg, "call", "svc", "get_item", "-r")
	if code != 0 {
		t.Fatalf("expected exit 0, got %d", code)
	}
	// Raw mode: no envelope wrapper, just the upstream JSON
	var raw map[string]any
	if err := json.Unmarshal([]byte(stdout), &raw); err != nil {
		t.Fatalf("raw output not valid JSON: %v\nstdout: %s", err, stdout)
	}
	if _, ok := raw["ok"]; ok {
		t.Errorf("raw mode should not produce an envelope, got ok field")
	}
	if raw["id"] != float64(42) {
		t.Errorf("expected id=42, got %v", raw["id"])
	}
}

func TestIntegrationCLICall_ToonFormat(t *testing.T) {
	t.Parallel()
	cfg := callSetup(t, map[string]string{
		"get_item": `{"id":42,"name":"widget"}`,
	})
	stdout, _, code := runCLI(t, cfg, "call", "svc", "get_item", "-t")
	if code != 0 {
		t.Fatalf("expected exit 0, got %d", code)
	}
	if strings.HasPrefix(strings.TrimSpace(stdout), "{") {
		t.Errorf("expected toon format, got JSON: %s", stdout)
	}
	if !strings.Contains(stdout, "name: widget") {
		t.Errorf("expected toon field rendering, got: %s", stdout)
	}
}

func TestIntegrationCLICall_WithProjection(t *testing.T) {
	t.Parallel()
	cfg := callSetup(t, map[string]string{
		"get_item": `{"id":1,"secret":"hidden","name":"Alice"}`,
	})
	configtest.WriteProjections(t, cfg, configtest.ProjectionFile{
		ServerName: "svc",
		Tools: map[string]*config.ProjectionConfig{
			"get_item": {
				Exclude: []string{"secret"},
			},
		},
	})

	stdout, _, code := runCLI(t, cfg, "call", "svc", "get_item")
	if code != 0 {
		t.Fatalf("expected exit 0, got %d", code)
	}
	if strings.Contains(stdout, "hidden") {
		t.Errorf("projected field 'secret' should be excluded, got: %s", stdout)
	}
	var env struct {
		Excluded []string `json:"excluded"`
	}
	if err := json.Unmarshal([]byte(stdout), &env); err != nil {
		t.Fatalf("parse envelope: %v", err)
	}
	found := false
	for _, e := range env.Excluded {
		if e == ".secret" {
			found = true
		}
	}
	if !found {
		t.Errorf("expected '.secret' in excluded list, got %v", env.Excluded)
	}
}

func TestIntegrationCLICall_ProjectionFlagTriesARuleInPlaceOfTheSavedOneAndSavesNothing(t *testing.T) {
	t.Parallel()
	cfg := callSetup(t, map[string]string{"get_item": `{"id":7,"title":"kept","body":"long body"}`})
	configtest.WriteProjections(t, cfg, configtest.ProjectionFile{
		ServerName: "svc",
		Tools:      map[string]*config.ProjectionConfig{"get_item": {Exclude: []string{"title"}}},
	})
	before := testutil.ReadFile(t, config.ServerPath(cfg, "svc"))

	saved, _, _ := runCLI(t, cfg, "call", "svc", "get_item")
	candidate, _, _ := runCLI(t, cfg, "call", "svc", "get_item", "--projection", `{"exclude":["body"]}`)

	if strings.Contains(saved, `"title"`) || !strings.Contains(saved, `"body"`) {
		t.Errorf("saved rule output = %s, want title cut and body kept", saved)
	}
	if !strings.Contains(candidate, `"title"`) || strings.Contains(candidate, `"body"`) {
		t.Errorf("candidate rule output = %s, want body cut and title kept (the saved rule not merged in)", candidate)
	}
	if after := testutil.ReadFile(t, config.ServerPath(cfg, "svc")); string(after) != string(before) {
		t.Errorf("trying a rule changed the server file:\n%s", after)
	}
}

func TestIntegrationCLICall_ProjectionFlagFormatKeyChoosesTheOutputLikeASavedRule(t *testing.T) {
	t.Parallel()
	cfg := callSetup(t, map[string]string{"get_item": `{"id":7,"title":"kept","body":"long body"}`})

	out, _, _ := runCLI(t, cfg, "call", "svc", "get_item", "--projection", `{"format":"toon"}`)

	if strings.Contains(out, `"data"`) || !strings.Contains(out, "title") {
		t.Errorf("output = %s, want TOON, not the JSON envelope", out)
	}
}

func TestIntegrationCLICall_ToolError_ExitsOne(t *testing.T) {
	t.Parallel()
	cfg := callSetup(t, map[string]string{
		"fail_tool": `{"__mcp_error":"something went wrong"}`,
	})
	_, stderr, code := runCLI(t, cfg, "call", "svc", "fail_tool")
	if code != 1 {
		t.Errorf("expected exit 1 on tool error, got %d", code)
	}
	if !strings.Contains(stderr, "something went wrong") {
		t.Errorf("expected error message in stderr, got: %s", stderr)
	}
}

func TestIntegrationCLICall_ServerNotFound_ExitsTwo(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	testutil.WriteFile(t, filepath.Join(cfg, "config.yaml"), "")
	_, stderr, code := runCLI(t, cfg, "call", "nosuchserver", "some_tool")
	if code != 2 {
		t.Errorf("expected exit 2 for unknown server, got %d", code)
	}
	if !strings.Contains(stderr, "nosuchserver") {
		t.Errorf("expected server name in stderr, got: %s", stderr)
	}
}

func TestIntegrationCLICall_MissingArgs_ExitsTwo(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	testutil.WriteFile(t, filepath.Join(cfg, "config.yaml"), "")
	_, _, code := runCLI(t, cfg, "call", "svc")
	if code != 2 {
		t.Errorf("expected exit 2 for missing tool arg, got %d", code)
	}
}

func TestIntegrationCLICall_OutputModesAreMutuallyExclusive(t *testing.T) {
	t.Parallel()
	_, stderr, code := runCLI(t, t.TempDir(), "call", "svc", "tool", "-j", "-r")
	if code != 2 || !strings.Contains(stderr, "choose only one") {
		t.Fatalf("call exited %d: %s", code, stderr)
	}
}

func TestIntegrationCLICall_Help(t *testing.T) {
	t.Parallel()
	stdout, stderr, code := runCLI(t, t.TempDir(), "call", "--help")
	if code != 0 || !strings.Contains(stdout, "--raw") || stderr != "" {
		t.Fatalf("call help exited %d: stdout=%q stderr=%q", code, stdout, stderr)
	}
}

func TestIntegrationCLICall_DashEscapesLiteralToolName(t *testing.T) {
	t.Parallel()
	cfg := callSetup(t, map[string]string{"-r": `{"literal":true}`})
	stdout, stderr, code := runCLI(t, cfg, "call", "svc", "--", "-r")
	if code != 0 || !strings.Contains(stdout, `"literal"`) {
		t.Fatalf("call exited %d: stdout=%q stderr=%q", code, stdout, stderr)
	}
}

func TestIntegrationCLICall_InvalidJSON_ExitsTwo(t *testing.T) {
	t.Parallel()
	cfg := callSetup(t, map[string]string{"get_item": `{}`})
	_, stderr, code := runCLI(t, cfg, "call", "svc", "get_item", "not-json")
	if code != 2 {
		t.Errorf("expected exit 2 for invalid JSON params, got %d", code)
	}
	if !strings.Contains(stderr, "JSON") {
		t.Errorf("expected JSON error message, got: %s", stderr)
	}
}

func TestIntegrationCLICall_OutputIsValidJSON(t *testing.T) {
	t.Parallel()
	cfg := callSetup(t, map[string]string{
		"list_items": `[{"id":1},{"id":2},{"id":3}]`,
	})
	stdout, _, code := runCLI(t, cfg, "call", "svc", "list_items")
	if code != 0 {
		t.Fatalf("expected exit 0, got %d", code)
	}
	var v any
	if err := json.Unmarshal([]byte(stdout), &v); err != nil {
		t.Errorf("stdout must be valid JSON for piping to jq: %v\nstdout: %s", err, stdout)
	}
}

func TestIntegrationCLICall_ConfigFormatToon(t *testing.T) {
	t.Parallel()
	cfg := callSetup(t, map[string]string{
		"get_item": `{"id":1,"name":"thing"}`,
	})
	fixtureConfig := config.DefaultConfig()
	fixtureConfig.ResponseFormat = "toon"
	configtest.WriteConfig(t, cfg, fixtureConfig)

	stdout, _, code := runCLI(t, cfg, "call", "svc", "get_item")
	if code != 0 {
		t.Fatalf("expected exit 0, got %d", code)
	}
	if !strings.Contains(stdout, "name: thing") {
		t.Errorf("expected toon format from config default, got: %s", stdout)
	}
	if strings.HasPrefix(strings.TrimSpace(stdout), "{") {
		t.Errorf("expected toon format, got JSON: %s", stdout)
	}
}

func TestIntegrationCLICall_FlagOverridesConfigFormat(t *testing.T) {
	t.Parallel()
	cfg := callSetup(t, map[string]string{
		"get_item": `{"id":1}`,
	})
	fixtureConfig := config.DefaultConfig()
	fixtureConfig.ResponseFormat = "toon"
	configtest.WriteConfig(t, cfg, fixtureConfig)

	stdout, _, code := runCLI(t, cfg, "call", "-j", "svc", "get_item")
	if code != 0 {
		t.Fatalf("expected exit 0, got %d", code)
	}
	var env struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal([]byte(stdout), &env); err != nil {
		t.Errorf("-j flag should produce JSON envelope: %v\nstdout: %s", err, stdout)
	}
}

func TestIntegrationCLICall_WarnsAboutTheRemovedMiniFormatAndRunsOnDefaults(t *testing.T) {
	t.Parallel()
	cfg := callSetup(t, map[string]string{
		"get_item": `{"id":1}`,
	})
	fixtureConfig := config.DefaultConfig()
	fixtureConfig.ResponseFormat = "mini"
	configtest.WriteConfig(t, cfg, fixtureConfig)

	_, stderr, code := runCLI(t, cfg, "call", "svc", "get_item")
	if code != 0 {
		t.Fatalf("call exited %d, want it to run on the default settings: %s", code, stderr)
	}
	if !strings.Contains(stderr, "toon") || !strings.Contains(stderr, "config.yaml") {
		t.Errorf("expected a warning naming config.yaml and toon as the replacement, got: %s", stderr)
	}
}

func TestIntegrationCLICall_StdinParams(t *testing.T) {
	t.Parallel()
	cfg := callSetup(t, map[string]string{"get_item": `{"id":42,"name":"widget"}`})
	stdout, _, code := runCLIWithStdin(t, cliStdinParams{
		Stdin:     `{"id":42}`,
		ConfigDir: cfg,
	}, "call", "svc", "get_item", "-")
	if code != 0 {
		t.Fatalf("call with stdin params should exit 0, got %d", code)
	}
	var env struct {
		Error string `json:"error"`
		Data  any    `json:"data"`
	}
	if err := json.Unmarshal([]byte(stdout), &env); err != nil {
		t.Fatalf("stdout not valid JSON: %v\nstdout: %s", err, stdout)
	}
	if env.Error != "" {
		t.Errorf("expected no error, got %q", env.Error)
	}
	if env.Data == nil {
		t.Error("expected data in envelope")
	}
}

func TestIntegrationCLICall_ProjectionWritesFile(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	respDir := t.TempDir()
	dir := mockFixtureDir(t, map[string]string{
		"get_item": `{"id":1,"secret":"hidden","name":"Alice"}`,
	})
	writeFakeServer(t, cfg, fakeServerParams{ServerName: "svc", Fixtures: dir})
	fixtureConfig := config.DefaultConfig()
	fixtureConfig.ResponseDir = respDir
	configtest.WriteConfig(t, cfg, fixtureConfig)

	configtest.WriteProjections(t, cfg, configtest.ProjectionFile{
		ServerName: "svc",
		Tools: map[string]*config.ProjectionConfig{
			"get_item": {
				Exclude: []string{"secret"},
			},
		},
	})

	stdout, _, code := runCLI(t, cfg, "call", "svc", "get_item")
	if code != 0 {
		t.Fatalf("expected exit 0, got %d\nstdout: %s", code, stdout)
	}
	var env struct {
		File  *string `json:"file"`
		Error string  `json:"error"`
	}
	if err := json.Unmarshal([]byte(stdout), &env); err != nil {
		t.Fatalf("parse envelope: %v\nstdout: %s", err, stdout)
	}
	if env.Error != "" {
		t.Fatalf("unexpected error: %s", env.Error)
	}
	if env.File == nil {
		t.Error("expected 'file' field in envelope when projection excluded fields, got nil")
	}
}

func TestIntegrationCLICall_NullResult_PreservesDataKey(t *testing.T) {
	t.Parallel()
	cfg := callSetup(t, map[string]string{"get_nothing": `null`})
	stdout, _, code := runCLI(t, cfg, "call", "-j", "svc", "get_nothing")
	if code != 0 {
		t.Fatalf("expected exit 0, got %d\nstdout: %s", code, stdout)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(stdout), &raw); err != nil {
		t.Fatalf("stdout not valid JSON: %v\nstdout: %s", err, stdout)
	}
	data, ok := raw["data"]
	if !ok {
		t.Fatalf("expected a 'data' key present even for a null result, got: %s", stdout)
	}
	if string(data) != "null" {
		t.Errorf(`expected "data":null, got "data":%s`, data)
	}
}

func TestIntegrationCLICall_ToonFormat_ZeroValuesPreserved(t *testing.T) {
	t.Parallel()
	cfg := callSetup(t, map[string]string{
		"list_items": `[{"count":0,"title":"Bug"},{"count":9,"title":"Feat"}]`,
	})
	stdout, _, code := runCLI(t, cfg, "call", "-t", "svc", "list_items")
	if code != 0 {
		t.Fatalf("expected exit 0, got %d", code)
	}
	if !strings.Contains(stdout, "0,Bug") {
		t.Errorf("toon must preserve zero values verbatim, got: %s", stdout)
	}
	if !strings.Contains(stdout, "9,Feat") {
		t.Errorf("expected tabular row for second item, got: %s", stdout)
	}
}

func TestIntegrationCLICall_UnreachableServer_ExitsNonZero(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	writeHTTPServer(t, cfg, httpServerParams{ServerName: "dead", URL: "http://127.0.0.1:19998"})
	_, stderr, code := runCLI(t, cfg, "call", "dead", "some_tool")
	want := "mini: Nothing is answering at http://127.0.0.1:19998. Check the URL, or start the server.\n"
	if code != 1 || stderr != want {
		t.Errorf("mini call on an unreachable URL server: exit %d, stderr %q; want exit 1, %q", code, stderr, want)
	}
}

func TestIntegrationCLICall_aSecondCtrlCQuitsWhileAStubbornServerIsStopping(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	started := filepath.Join(cfg, "started")
	configtest.WriteServer(t, cfg, config.ServerConfig{
		Name: "svc", Command: "sh", Args: []string{"-c", `trap '' INT TERM; : > "$0"; exec sleep 12`, started},
	})
	mini, exited, _ := startCLICommand(t, cfg, []string{"call", "svc", "get_item"})
	waitFor(t, "the server to start", func() bool { _, err := os.Stat(started); return err == nil })

	waitFor(t, "mini to exit after repeated Ctrl-C", func() bool {
		mini.Process.Signal(os.Interrupt) //nolint:errcheck // it may have exited since the last one
		return len(exited) > 0
	})

	var exit *exec.ExitError
	if err := <-exited; !errors.As(err, &exit) || exit.Exited() {
		t.Errorf("mini call ended with %v, want the second Ctrl-C to end it at once", err)
	}
}
