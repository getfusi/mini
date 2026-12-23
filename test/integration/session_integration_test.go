//go:build integration

package integration_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
)

func TestIntegrationSession_configureIndependentTools(t *testing.T) {
	t.Parallel()
	client := quickServer(t, map[string]string{
		"tool_a": `{"id":1,"secret":"hidden","title":"a"}`,
		"tool_b": `{"id":2,"secret":"visible","title":"b"}`,
	})
	client.setProjection(setProjectionParams{
		Server:      "svc",
		Tool:        "tool_a",
		Projection:  map[string]any{"exclude": []string{"secret"}},
		SessionOnly: true,
	})

	bA, _ := json.Marshal(client.execResult("svc", "tool_a", nil).Data)
	if strings.Contains(string(bA), "secret") {
		t.Errorf("tool_a: secret should be excluded, got: %s", bA)
	}

	bB, _ := json.Marshal(client.execResult("svc", "tool_b", nil).Data)
	if !strings.Contains(string(bB), "secret") {
		t.Errorf("tool_b: secret should be visible (different tool config), got: %s", bB)
	}
}

func TestIntegrationSession_multipleExecCallsShareProjection(t *testing.T) {
	t.Parallel()
	client := quickServer(t, map[string]string{"get_item": `{"id":1,"title":"hello","noise":"strip this"}`})
	client.setProjection(setProjectionParams{
		Server:      "svc",
		Tool:        "get_item",
		Projection:  map[string]any{"include_only": []string{"id", "title"}},
		SessionOnly: true,
	})

	for i := range 3 {
		b, _ := json.Marshal(client.execResult("svc", "get_item", nil).Data)
		if strings.Contains(string(b), "noise") {
			t.Errorf("call %d: 'noise' should be excluded by sticky projection", i+1)
		}
	}
}

const callLogName = "calls.jsonl"

// Its server logs each call to a file named relative to the folder the server runs in.
func perSessionServerConfig(t *testing.T) string {
	t.Helper()
	cfg := shortConfigDir(t)
	server := fakeServerConfig(fakeServerParams{
		ServerName: "svc",
		Fixtures:   mockFixtureDir(t, map[string]string{"get_item": `{"id":1}`}),
		ExtraArgs:  []string{"--call-log", callLogName},
	})
	server.SessionMode = config.SessionModePerSession
	configtest.WriteServer(t, cfg, server)
	return cfg
}

func requireCallsServedIn(t *testing.T, folder string, want int) {
	t.Helper()
	log, err := os.ReadFile(filepath.Join(folder, callLogName)) //fileiolint:allow the fake server writes it
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if got := strings.Count(string(log), "\n"); got != want {
		t.Errorf("servers running in %s got %d calls, want %d", folder, got, want)
	}
}

func TestIntegrationSession_perSessionServerRunsInItsChatsFolder(t *testing.T) {
	t.Parallel()
	cfg := perSessionServerConfig(t)
	folderA, folderB := t.TempDir(), filepath.Join(t.TempDir(), "проект 100% B")
	if err := os.Mkdir(folderB, 0o700); err != nil {
		t.Fatal(err)
	}
	chatA := connectIn(t, cfg, folderA)
	chatB := connectIn(t, cfg, folderB)
	waitForDaemonServersConnected(t, cfg)

	chatA.execResult("svc", "get_item", nil)
	chatB.execResult("svc", "get_item", nil)
	requireCallsServedIn(t, folderA, 1)
	requireCallsServedIn(t, folderB, 1)

	stopDaemons(cfg)
	chatB.mustCall("tools/list", map[string]any{}) // B's mini starts the new daemon, in B
	waitForDaemonServersConnected(t, cfg)
	chatA.execResult("svc", "get_item", nil)
	requireCallsServedIn(t, folderA, 2)
	requireCallsServedIn(t, folderB, 1)
}

func TestIntegrationSession_perSessionServerIsNotStartedElsewhereOnceItsChatsFolderIsGone(t *testing.T) {
	t.Parallel()
	cfg := perSessionServerConfig(t)
	folder := filepath.Join(t.TempDir(), "worktree")
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	chat := connectIn(t, cfg, folder) // also starts the daemon there
	waitForDaemonServersConnected(t, cfg)
	if err := os.Remove(folder); err != nil {
		t.Fatal(err)
	}

	result := chat.execResult("svc", "get_item", nil)

	if !result.IsError || !strings.Contains(result.Text, "folder this chat was started in no longer exists") {
		t.Errorf("call = %+v, want an error saying the chat's folder is gone", result)
	}
}
