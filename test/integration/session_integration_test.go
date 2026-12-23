//go:build integration

package integration_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
func callLoggingServer(t *testing.T) config.ServerConfig {
	t.Helper()
	return fakeServerConfig(fakeServerParams{
		ServerName: "svc",
		Fixtures:   mockFixtureDir(t, map[string]string{"get_item": `{"id":1}`}),
		ExtraArgs:  []string{"--call-log", callLogName},
	})
}

func perSessionServerConfig(t *testing.T) string {
	t.Helper()
	cfg := shortConfigDir(t)
	server := callLoggingServer(t)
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

func waitForProcesses(t *testing.T, server config.ServerConfig, want int) {
	t.Helper()
	fixtures := server.Args[1] // unique to this test
	deadline := time.Now().Add(10 * time.Second)
	for len(pgrep(fixtures)) != want {
		if time.Now().After(deadline) {
			t.Fatalf("%d processes of the server run, want %d", len(pgrep(fixtures)), want)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestIntegrationSession_aServerRunsOncePerFolder(t *testing.T) {
	t.Parallel()
	cfg, server := shortConfigDir(t), callLoggingServer(t)
	configtest.WriteServer(t, cfg, server)
	daemonFolder, folderA, folderB := t.TempDir(), t.TempDir(), t.TempDir()
	chat := connectIn(t, cfg, daemonFolder) // its mini starts the daemon there
	waitForDaemonServersConnected(t, cfg)
	firstInA, secondInA, chatInB := connectIn(t, cfg, folderA), connectIn(t, cfg, folderA), connectIn(t, cfg, folderB)

	for _, c := range []*mcpClient{chat, firstInA, secondInA, chatInB} {
		c.execResult("svc", "get_item", nil)
	}
	requireCallsServedIn(t, daemonFolder, 1)
	requireCallsServedIn(t, folderA, 2)
	requireCallsServedIn(t, folderB, 1)
	waitForProcesses(t, server, 3)

	server.ToolTimeout = "20s"
	configtest.WriteServer(t, cfg, server)
	waitForProcesses(t, server, 1)
	firstInA.waitUntilCallSucceeds("svc", "get_item")
	waitForProcesses(t, server, 2)

	if err := os.Remove(filepath.Join(cfg, "servers", "svc.yaml")); err != nil {
		t.Fatal(err)
	}
	waitForProcesses(t, server, 0)
}

func TestIntegrationSession_stoppingTheDaemonLeavesNoFoldersServer(t *testing.T) {
	t.Parallel()
	cfg, server := shortConfigDir(t), callLoggingServer(t)
	configtest.WriteServer(t, cfg, server)
	startDaemon(t, cfg)
	connectIn(t, cfg, t.TempDir()).execResult("svc", "get_item", nil)
	waitForProcesses(t, server, 2)

	stopDaemons(cfg)

	waitForProcesses(t, server, 0)
}

func TestIntegrationSession_deletingTheDaemonsFolderAffectsOnlyItsOwnChats(t *testing.T) {
	t.Parallel()
	cfg, server := shortConfigDir(t), callLoggingServer(t)
	configtest.WriteServer(t, cfg, server)
	daemonFolder, folderA := filepath.Join(t.TempDir(), "worktree"), t.TempDir()
	if err := os.Mkdir(daemonFolder, 0o700); err != nil {
		t.Fatal(err)
	}
	stranded := connectIn(t, cfg, daemonFolder) // its mini starts the daemon there
	waitForDaemonServersConnected(t, cfg)
	chatInA := connectIn(t, cfg, folderA)
	if err := os.Remove(daemonFolder); err != nil {
		t.Fatal(err)
	}

	server.ToolTimeout = "20s"
	configtest.WriteServer(t, cfg, server)
	chatInA.waitUntilCallSucceeds("svc", "get_item")
	result := stranded.execResult("svc", "get_item", nil)

	if !result.IsError || !strings.Contains(result.Text, "folder this chat was started in no longer exists") {
		t.Errorf("call = %+v, want an error saying the chat's folder is gone", result)
	}
}
