//go:build integration

package integration_test

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestIntegrationSkills_DaemonServesConfigureServerWithoutAnyUpstream(t *testing.T) {
	t.Parallel()
	client := startModernClientWithoutInitialize(t, shortConfigDir(t), "daemon")

	var list struct {
		Skills []struct {
			URI       string `json:"uri"`
			Resources []struct {
				Size int `json:"size"`
			} `json:"resources"`
		} `json:"skills"`
	}
	mustDecode(t, client.callModern(t, "skills/list", nil), &list)
	if len(list.Skills) != 1 || list.Skills[0].URI != "skill://configure-server/SKILL.md" ||
		len(list.Skills[0].Resources) != 1 {
		t.Fatalf("skills/list = %+v, want configure-server with one file", list.Skills)
	}

	var read struct {
		Contents []struct{ Text string } `json:"contents"`
	}
	mustDecode(t, client.callModern(t, "resources/read", map[string]any{"uri": list.Skills[0].URI}), &read)
	if len(read.Contents) != 1 || len(read.Contents[0].Text) != list.Skills[0].Resources[0].Size ||
		!strings.HasPrefix(read.Contents[0].Text, "---\nname: configure-server\n") {
		t.Errorf("resources/read = %.120q, want the listed SKILL.md", read.Contents)
	}
}

func mustDecode(t *testing.T, raw json.RawMessage, into any) {
	t.Helper()
	if err := json.Unmarshal(raw, into); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
}
