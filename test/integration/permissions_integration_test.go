//go:build integration

package integration_test

import (
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/config"
)

func TestIntegrationPermissions_disabledToolIsNeitherListedNorCallable(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	dir := mockFixtureDir(t, map[string]string{"enabled_tool": `{"id":1}`, "disabled_tool": `{"id":2}`})
	writeFakeServer(t, cfg, fakeServerParams{
		ServerName:  "svc",
		Fixtures:    dir,
		Permissions: &config.PermissionsConfig{Tools: map[string]config.Permission{"disabled_tool": "disabled"}},
	})
	client := startServer(t, cfg)

	text := client.listTools()
	if !strings.Contains(text, "enabled_tool") || strings.Contains(text, "disabled_tool") {
		t.Errorf("tools/list should show enabled_tool and not disabled_tool, got: %q", text)
	}
	if _, isErr := client.nativeCallError("svc", "disabled_tool"); !isErr {
		t.Error("call on disabled tool should fail")
	}
}
