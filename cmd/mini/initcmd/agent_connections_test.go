//go:build test

package initcmd

import (
	"os"
	"reflect"
	"testing"

	"github.com/getfusi/mini/internal/agents"
	"github.com/getfusi/mini/internal/config"
)

func TestExistingMini_UnknownDefaultConfigIsInactive(t *testing.T) {
	t.Setenv("HOME", "")
	t.Setenv("USERPROFILE", "")
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	check := miniEntryCheck{configDir: t.TempDir(), selfPath: executable}
	entry := agents.Server{Config: config.ServerConfig{Command: executable, Args: []string{"connect"}}}
	if got := check.existingMini(map[string]agents.Server{"mini": entry}); got != MiniEntryInactive {
		t.Fatalf("existingMini = %v, want inactive when its implicit config directory is unknown", got)
	}
}

func TestClassifyAgents_byTheirMiniEntry(t *testing.T) {
	f := newApplyFixture(t)
	cursor := f.write(
		t,
		"Cursor",
		`{"mcpServers":{"mini":{"command":"/opt/old/mini","args":["connect"],"disabled":true}}}`,
	)
	desktop := f.write(t, "Claude Desktop", `{"mcpServers":{"proxy":`+f.servingMini()+`}}`)
	claude := f.write(t, "Claude Code", `{"mcpServers":{}}`)

	c := classifyAgents(f.configDir, testSelf, []agents.Agent{cursor, desktop, claude})

	for _, group := range []struct {
		name string
		got  []agents.Agent
		want []string
	}{
		{"unconnected", c.NoMini, []string{"Claude Code"}},
		{"has a serving mini", c.MiniServes, []string{"Claude Desktop"}},
		{"has an inactive mini", c.MiniInactive, []string{"Cursor"}},
	} {
		if got := agentNames(group.got); !reflect.DeepEqual(got, group.want) {
			t.Errorf("%s = %v, want %v", group.name, got, group.want)
		}
	}
}
