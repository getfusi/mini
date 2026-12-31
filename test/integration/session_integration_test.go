//go:build integration

package integration_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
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

func serverLoggingCallsInItsFolder(t *testing.T) config.ServerConfig {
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
	server := serverLoggingCallsInItsFolder(t)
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
	chat := connectIn(t, cfg, folder)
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
	uniqueArgument := server.Args[1]
	deadline := time.Now().Add(10 * time.Second)
	for len(pgrep(uniqueArgument)) != want {
		if time.Now().After(deadline) {
			t.Fatalf("%d processes of the server run, want %d", len(pgrep(uniqueArgument)), want)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestIntegrationSession_aServerRunsOncePerFolder(t *testing.T) {
	t.Parallel()
	cfg, server := shortConfigDir(t), serverLoggingCallsInItsFolder(t)
	configtest.WriteServer(t, cfg, server)
	daemonFolder, folderA, folderB := t.TempDir(), t.TempDir(), t.TempDir()
	chat := connectIn(t, cfg, daemonFolder)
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

const controlFileName = "control"

func TestIntegrationSession_mainServerStartsInTheFolderForItsSessionMode(t *testing.T) {
	for name, tc := range map[string]struct {
		mode        config.SessionMode
		commandName string
		wantHome    bool
	}{
		"shared":          {mode: config.SessionModeShared, wantHome: true},
		"Chrome DevTools": {commandName: "chrome-devtools-mcp", wantHome: true},
		"per folder":      {},
	} {
		t.Run(name, func(t *testing.T) {
			home, project := t.TempDir(), t.TempDir()
			t.Setenv("HOME", home)
			cfg := startupFolderServerConfig(t, tc.mode, tc.commandName)
			connectIn(t, cfg, project)
			waitForDaemonServersConnected(t, cfg)
			want := project
			if tc.wantHome {
				want = home
			}
			if _, err := os.Stat(filepath.Join(want, controlFileName)); err != nil {
				t.Errorf("main server did not write its startup file in %s: %v", want, err)
			}
		})
	}
}

func startupFolderServerConfig(t *testing.T, mode config.SessionMode, commandName string) string {
	t.Helper()
	server := fakeServerConfig(fakeServerParams{
		ServerName: "svc",
		Fixtures:   mockFixtureDir(t, map[string]string{"get_item": `{"id":1}`}),
		ExtraArgs:  []string{"--control-file", controlFileName},
	})
	if commandName != "" {
		command := filepath.Join(t.TempDir(), commandName)
		if err := os.Symlink(server.Command, command); err != nil {
			t.Fatal(err)
		}
		server.Command = command
	}
	server.SessionMode = mode
	cfg := shortConfigDir(t)
	configtest.WriteServer(t, cfg, server)
	return cfg
}

func controlOfServerIn(t *testing.T, folder string) *FakeMCPControl {
	t.Helper()
	return &FakeMCPControl{addr: waitForControlFile(t, filepath.Join(folder, controlFileName)), t: t}
}

func TestIntegrationSession_aServerThatDiesMidCallIsReplacedOnlyInItsFolder(t *testing.T) {
	t.Parallel()
	cfg, server := shortConfigDir(t), serverLoggingCallsInItsFolder(t)
	server.Args = append(server.Args, "--control-file", controlFileName)
	configtest.WriteServer(t, cfg, server)
	connectIn(t, cfg, t.TempDir())
	waitForDaemonServersConnected(t, cfg)
	folderA, folderB := t.TempDir(), t.TempDir()
	chatInA, chatInB := connectIn(t, cfg, folderA), connectIn(t, cfg, folderB)
	chatInA.execResult("svc", "get_item", nil)
	chatInB.execResult("svc", "get_item", nil)
	serverInA, serverInB := controlOfServerIn(t, folderA), controlOfServerIn(t, folderB)

	serverInA.SetFault(map[string]any{"method": "tools/call", "type": "connection_drop"})
	text, isErr := chatInA.execToolAllowingProtocolError("svc", "get_item")
	if !isErr || !strings.Contains(text, "connection closed") {
		t.Fatalf("call whose server died = %q (error: %v), want it to fail with connection closed", text, isErr)
	}

	chatInB.execResult("svc", "get_item", nil)
	requireCallsServedIn(t, folderB, 2)
	if now := controlOfServerIn(t, folderB); now.addr != serverInB.addr {
		t.Error("the other folder's server was restarted, want it left running")
	}
	if result := chatInA.execResult("svc", "get_item", nil); result.IsError {
		t.Errorf("next call after the crash = %+v, want it to work on a new process", result)
	}
	requireCallsServedIn(t, folderA, 2)
	waitForProcesses(t, server, 3)
}

func TestIntegrationSession_aServerThatRunsOnlyOnceSuggestsSharedModeWhichWorks(t *testing.T) {
	t.Parallel()
	cfg := shortConfigDir(t)
	server := fakeServerConfig(fakeServerParams{
		ServerName: "svc",
		Fixtures:   mockFixtureDir(t, map[string]string{"get_item": `{"id":1}`}),
		ExtraArgs:  []string{"--lock-file", filepath.Join(t.TempDir(), "db.lock")},
	})
	configtest.WriteServer(t, cfg, server)
	connectIn(t, cfg, t.TempDir())
	waitForDaemonServersConnected(t, cfg)
	chatElsewhere := connectIn(t, cfg, t.TempDir())

	result := chatElsewhere.execResult("svc", "get_item", nil)
	hint := "if svc can only run one copy at a time, set session_mode: shared in " + config.ServerPath(cfg, "svc")
	if !result.IsError || !strings.Contains(result.Text, "during setup") || !strings.Contains(result.Text, hint) {
		t.Fatalf("call = %+v, want the server's exit and %q", result, hint)
	}

	server.SessionMode = config.SessionModeShared
	configtest.WriteServer(t, cfg, server)
	chatElsewhere.waitUntilCallSucceeds("svc", "get_item")
}

func serverThatRefusesADeletedFolder(t *testing.T, fixtures string) config.ServerConfig {
	t.Helper()
	server := fakeServerConfig(fakeServerParams{ServerName: "svc", Fixtures: fixtures})
	startUnlessDeleted := `/bin/pwd -P >/dev/null && exec "$0" "$@"`
	server.Args = append([]string{"-c", startUnlessDeleted, server.Command}, server.Args...)
	server.Command = "/bin/sh"
	return server
}

func waitForProcessToEnd(t *testing.T, pattern string, pid int) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for slices.Contains(pgrep(pattern), pid) {
		if time.Now().After(deadline) {
			t.Fatal("the server's first main process still runs, want it replaced after the edit")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestIntegrationSession_deletingTheDaemonsFolderAffectsOnlyItsOwnChatsOnceTheServerRestarts(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // the main server restarts there
	cfg, fixtures := shortConfigDir(t), mockFixtureDir(t, map[string]string{"get_item": `{"id":1}`})
	server := serverThatRefusesADeletedFolder(t, fixtures)
	configtest.WriteServer(t, cfg, server)
	daemonFolder := filepath.Join(t.TempDir(), "worktree")
	if err := os.Mkdir(daemonFolder, 0o700); err != nil {
		t.Fatal(err)
	}
	stranded := connectIn(t, cfg, daemonFolder)
	waitForDaemonServersConnected(t, cfg)
	chatElsewhere := connectIn(t, cfg, t.TempDir())
	mainProcess := pgrep(fixtures)
	if len(mainProcess) != 1 {
		t.Fatalf("%d processes of the server run, want only the main one", len(mainProcess))
	}
	if err := os.Remove(daemonFolder); err != nil {
		t.Fatal(err)
	}

	if result := stranded.execResult("svc", "get_item", nil); result.IsError {
		t.Fatalf("call while the main process still runs = %+v, want it to succeed", result)
	}

	server.ToolTimeout = "20s"
	configtest.WriteServer(t, cfg, server)
	waitForProcessToEnd(t, fixtures, mainProcess[0])
	waitUntilListed(t, chatElsewhere, listing{tool: "svc__get_item", listed: true})
	chatElsewhere.waitUntilCallSucceeds("svc", "get_item")
	result := stranded.execResult("svc", "get_item", nil)
	if !result.IsError || !strings.Contains(result.Text, "folder this chat was started in no longer exists") {
		t.Errorf("call after the restart = %+v, want an error saying the chat's folder is gone", result)
	}
}
