//go:build integration

package integration_test

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestIntegrationSkills_DaemonServesConfigureServerWithoutAnyUpstream(t *testing.T) {
	t.Parallel()
	const uri = "skill://configure-server/SKILL.md"
	client := startModernClientWithoutInitialize(t, shortConfigDir(t), "daemon")

	if list := client.callModern(t, "skills/list", nil); !strings.Contains(string(list), uri) {
		t.Fatalf("skills/list = %s, want %s", list, uri)
	}

	var read struct {
		Contents []struct{ URI, Text string } `json:"contents"`
	}
	raw := client.callModern(t, "resources/read", map[string]any{"uri": uri})
	if err := json.Unmarshal(raw, &read); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
	if len(read.Contents) != 1 || read.Contents[0].URI != uri || read.Contents[0].Text == "" {
		t.Errorf("resources/read = %.120q, want the text of %s", read.Contents, uri)
	}
}
