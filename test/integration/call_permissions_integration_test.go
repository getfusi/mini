//go:build integration

package integration_test

import (
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/config"
)

func callSetupWithPerms(t *testing.T, fixtures map[string]string, permissions *config.PermissionsConfig) string {
	t.Helper()
	cfg := t.TempDir()
	dir := mockFixtureDir(t, fixtures)
	writeFakeServer(t, cfg, fakeServerParams{ServerName: "svc", Fixtures: dir, Permissions: permissions})
	return cfg
}

func TestIntegrationCLICall_ToolMissingFromAllowList_NotFound(t *testing.T) {
	t.Parallel()
	cfg := callSetupWithPerms(t, map[string]string{"new_tool": `{"id":1}`},
		&config.PermissionsConfig{NewTools: "disabled", Tools: map[string]config.Permission{"other_tool": "enabled"}})
	_, stderr, code := runCLI(t, cfg, "call", "svc", "new_tool")
	if code != 1 || !strings.Contains(stderr, "tool not found") {
		t.Errorf(
			"call to a tool without a line under new_tools: disabled = exit %d, stderr %q; want 1 and tool not found",
			code,
			stderr,
		)
	}
}

func TestIntegrationCLICall_DisabledTool_NotFound(t *testing.T) {
	t.Parallel()
	cfg := callSetupWithPerms(t, map[string]string{"secret_tool": `{"id":1}`},
		&config.PermissionsConfig{Tools: map[string]config.Permission{"secret_tool": "disabled"}})
	_, stderr, code := runCLI(t, cfg, "call", "svc", "secret_tool")
	if code != 1 {
		t.Errorf("disabled tool should exit 1, got %d", code)
	}
	if !strings.Contains(stderr, "tool not found") {
		t.Errorf("expected 'tool not found' in stderr, got: %s", stderr)
	}
}
