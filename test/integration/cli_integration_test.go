//go:build integration

package integration_test

import (
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
	"github.com/getfusi/mini/internal/mcptest"
	"github.com/getfusi/mini/internal/testutil"
)

func TestIntegrationCLIVersion(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{{"version"}, {"--version"}} {
		stdout, _, code := runCLI(t, t.TempDir(), args...)
		if code != 0 {
			t.Errorf("%v exited %d", args, code)
		}
		if v := strings.TrimSpace(stdout); v != stampedVersion {
			t.Errorf("%v output %q, want %q", args, v, stampedVersion)
		}
	}
}

func TestIntegrationCLIUnknownCommand(t *testing.T) {
	t.Parallel()
	_, _, code := runCLI(t, t.TempDir(), "boguscommand")
	if code != 2 {
		t.Errorf("unknown command should exit 2, got %d", code)
	}
}

func TestIntegrationCLIRmMissingName_ExitsTwo(t *testing.T) {
	t.Parallel()
	_, _, code := runCLI(t, t.TempDir(), "rm")
	if code != 2 {
		t.Errorf("rm with no NAME should exit 2, got %d", code)
	}
}

func TestIntegrationCLILoginMissingName_ExitsTwo(t *testing.T) {
	t.Parallel()
	_, _, code := runCLI(t, t.TempDir(), "login")
	if code != 2 {
		t.Errorf("login with no server name should exit 2, got %d", code)
	}
}

func TestIntegrationCLILsTooManyArgs_ExitsTwo(t *testing.T) {
	t.Parallel()
	_, _, code := runCLI(t, t.TempDir(), "ls", "a", "b", "c")
	if code != 2 {
		t.Errorf("ls with 3 args should exit 2, got %d", code)
	}
}

func TestIntegrationCLIStatusWithInvalidConfigWarnsAndRunsOnDefaults(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	settings := filepath.Join(cfg, "config.yaml")
	testutil.WriteFile(t, settings, "not: valid: yaml: :::")
	_, stderr, code := runCLI(t, cfg, "status")
	if code != 0 || !strings.Contains(stderr, settings) {
		t.Errorf("status = (exit %d, %q), want exit 0 and a warning naming %s", code, stderr, settings)
	}
}

func TestIntegrationCLI_ls_Empty(t *testing.T) {
	t.Parallel()
	stdout, _, code := runCLI(t, t.TempDir(), "ls")
	if code != 0 {
		t.Errorf("ls with empty config should exit 0, got %d", code)
	}
	if !strings.Contains(stdout, "no servers") {
		t.Errorf("expected 'no servers' in output, got: %q", stdout)
	}
}

func TestIntegrationCLI_ls_ServerListsTools(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	dir := mockFixtureDir(t, map[string]string{
		"get_item":   `{"id":1}`,
		"list_items": `[]`,
	})
	writeFakeServer(t, cfg, fakeServerParams{ServerName: "svc", Fixtures: dir})

	stdout, _, code := runCLI(t, cfg, "ls", "svc")
	if code != 0 {
		t.Fatalf("ls <server> should exit 0, got %d\nstdout: %s", code, stdout)
	}
	if !strings.Contains(stdout, "get_item") {
		t.Errorf("expected tool name in output, got: %s", stdout)
	}
	if !strings.Contains(stdout, "TOOL") {
		t.Errorf("expected TOOL header in output, got: %s", stdout)
	}
}

func TestIntegrationCLI_aBrokenServerFileOnlyAffectsThatServer(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	writeFakeServer(
		t,
		cfg,
		fakeServerParams{ServerName: "svc", Fixtures: mockFixtureDir(t, map[string]string{"get_item": `{"id":1}`})},
	)
	testutil.WriteFile(t, config.ServerPath(cfg, "broken"), "command: [unclosed\n")

	t.Run("ls shows it as invalid and checks the rest", func(t *testing.T) {
		stdout, stderr, code := runCLI(t, cfg, "ls")
		listed := strings.Join(strings.Fields(stdout), " ")
		if code != 0 || !strings.Contains(listed, "svc stdio ready") ||
			!strings.Contains(listed, "broken - invalid") {
			t.Errorf(
				"ls = exit %d, stdout %q, stderr %q; want svc ready and broken invalid",
				code,
				stdout,
				stderr,
			)
		}
	})
	t.Run("another server still lists its tools", func(t *testing.T) {
		stdout, stderr, code := runCLI(t, cfg, "ls", "svc")
		if code != 0 || !strings.Contains(stdout, "get_item") {
			t.Errorf("ls svc = exit %d, stdout %q, stderr %q; want svc's tools", code, stdout, stderr)
		}
	})
	for _, command := range []string{"status", "test"} {
		t.Run(command+" checks the rest and fails for it", func(t *testing.T) {
			stdout, _, code := runCLI(t, cfg, command)
			if code == 0 || !strings.Contains(stdout, "broken") || !strings.Contains(stdout, "svc") {
				t.Errorf("%s = exit %d, stdout %q; want non-zero, with a row for broken and svc", command, code, stdout)
			}
		})
	}
}

func writeInvalidProjection(t *testing.T, configDir, serverName string) {
	t.Helper()
	configtest.WriteRawProjections(
		configtest.WriteRawProjectionsParams{
			T:           t,
			Dir:         configDir,
			ServerName:  serverName,
			Projections: "get_item: {include_only: 5}\n",
		},
	)
}

func TestIntegrationCLI_test_reportsEachServerOnceWhateverFailedToLoad(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	fixtures := mockFixtureDir(t, map[string]string{"get_item": `{"id":1}`})
	writeFakeServer(t, cfg, fakeServerParams{ServerName: "svc", Fixtures: fixtures})
	writeFakeServer(t, cfg, fakeServerParams{ServerName: "unprojected", Fixtures: fixtures})
	writeInvalidProjection(t, cfg, "unprojected")
	configtest.WriteServer(t, cfg, config.ServerConfig{Name: "unreachable", Command: "/no/such/server"})
	writeInvalidProjection(t, cfg, "unreachable")
	testutil.WriteFile(
		t,
		config.ServerPath(cfg, "web"),
		"transport: http\nurl: https://example.com/mcp\nhandshake_timeout: nonsense\n",
	)
	testutil.WriteFile(t, config.ServerPath(cfg, "multiline-yaml-error"), "command: echo\nenabled: maybe\n")

	stdout, _, code := runCLI(t, cfg, "test")

	if code == 0 || !strings.Contains(stdout, "1 passed, 4 failed") {
		t.Errorf("test = exit %d, stdout %q; want 1 passed, 4 failed", code, stdout)
	}
	for line := range strings.Lines(strings.TrimSpace(stdout)) {
		if !strings.HasPrefix(line, "PASS") && !strings.HasPrefix(line, "FAIL") && strings.TrimSpace(line) != "" &&
			!strings.Contains(line, "passed") {
			t.Errorf("test printed %q outside any row; a multi-line error broke its row apart", line)
		}
	}
	if rows := testRowsFor(stdout, "unprojected"); len(rows) != 1 || rows[0][0] != "FAIL" {
		t.Errorf("unprojected rows = %q; want one FAIL row, for its projections", rows)
	}
	if want := "/no/such/server: no such file or directory; projections: parse "; !strings.Contains(stdout, want) {
		t.Errorf("stdout %q; want unreachable's connect error, then its projections mistake: %q", stdout, want)
	}
	if rows := testRowsFor(stdout, "web"); len(rows) != 1 || rows[0][2] == "stdio" {
		t.Errorf("web rows = %q; its file didn't load, so its transport isn't known", rows)
	}
}

func testRowsFor(stdout, server string) [][]string {
	var rows [][]string
	for line := range strings.Lines(stdout) {
		if fields := strings.Fields(line); len(fields) > 2 && fields[1] == server {
			rows = append(rows, fields)
		}
	}
	return rows
}

func TestIntegrationCLI_test_failsForBrokenProjectionsEvenWithNoServerToCheck(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	disabled := false
	configtest.WriteServer(t, cfg, config.ServerConfig{Name: "off", Command: "echo", Enabled: &disabled})
	writeInvalidProjection(t, cfg, "off")

	stdout, _, code := runCLI(t, cfg, "test")

	if code == 0 || !strings.Contains(stdout, "off") || !strings.Contains(stdout, "projection get_item: ") {
		t.Errorf("test = exit %d, stdout %q; want non-zero with a row for off's projections mistake", code, stdout)
	}
}

func TestIntegrationCLI_ls_ToolDetail(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	dir := mockFixtureDir(t, map[string]string{
		"get_item":   `{"id":1}`,
		"list_items": `[]`,
	})
	writeFakeServer(t, cfg, fakeServerParams{ServerName: "svc", Fixtures: dir})

	stdout, _, code := runCLI(t, cfg, "ls", "svc", "get_item")
	if code != 0 {
		t.Fatalf("ls <server> <tool> should exit 0, got %d\nstdout: %s", code, stdout)
	}
	if !strings.Contains(stdout, "get_item") {
		t.Errorf("expected tool name in detail output, got: %s", stdout)
	}
}

func TestIntegrationCLI_ls_UnknownServer(t *testing.T) {
	t.Parallel()
	_, stderr, code := runCLI(t, t.TempDir(), "ls", "ghost")
	if code == 0 {
		t.Error("ls with unknown server should exit non-zero")
	}
	if !strings.Contains(stderr, "ghost") {
		t.Errorf("expected server name in error output, got: %q", stderr)
	}
}

func TestIntegrationCLI_ls_UnknownTool(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	dir := mockFixtureDir(t, map[string]string{"get_item": `{"id":1}`})
	writeFakeServer(t, cfg, fakeServerParams{ServerName: "svc", Fixtures: dir})

	_, stderr, code := runCLI(t, cfg, "ls", "svc", "nonexistent_tool")
	if code == 0 {
		t.Error("ls with unknown tool should exit non-zero")
	}
	if !strings.Contains(stderr, "nonexistent_tool") {
		t.Errorf("expected tool name in error output, got: %q", stderr)
	}
}

func TestIntegrationCLI_add_ThenLs(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	runCLI(t, cfg, "add", "myserver", "--url", "http://example.com/mcp", "--no-connect")
	stdout, _, code := runCLI(t, cfg, "ls")
	if code != 0 || !strings.Contains(stdout, "myserver") || !strings.Contains(stdout, "http") {
		t.Errorf("ls after add: code=%d, output=%q; want myserver listed with its http transport", code, stdout)
	}
}

func TestIntegrationCLI_add_UrlCreatesFile(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	_, _, code := runCLI(t, cfg, "add", "myserver", "--url", "http://example.com/mcp", "--no-connect")
	if code != 0 {
		t.Fatalf("add should exit 0, got %d", code)
	}
	if _, err := os.Stat(filepath.Join(cfg, "servers", "myserver.yaml")); err != nil {
		t.Errorf("expected servers/myserver.yaml to exist: %v", err)
	}
}

func TestIntegrationCLI_add_CommandCreatesFile(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	_, _, code := runCLI(
		t,
		cfg,
		"add",
		"myserver",
		"--",
		"npx",
		"-y",
		"@modelcontextprotocol/server-filesystem",
		"/tmp",
	)
	if code != 0 {
		t.Fatalf("add with command should exit 0, got %d", code)
	}
	if data := testutil.ReadFile(t, filepath.Join(cfg, "servers", "myserver.yaml")); !strings.Contains(
		string(data),
		"command",
	) {
		t.Errorf("server YAML should contain the command field, got: %s", data)
	}
}

func TestIntegrationCLI_add_InvalidName(t *testing.T) {
	t.Parallel()
	_, stderr, code := runCLI(t, t.TempDir(), "add", "bad/name", "--url", "http://example.com", "--no-connect")
	if code == 0 || !strings.Contains(stderr, "invalid server name") {
		t.Errorf("expected non-zero exit + 'invalid server name', got code=%d stderr=%q", code, stderr)
	}
}

func TestIntegrationCLI_add_NoURLOrCommand(t *testing.T) {
	t.Parallel()
	_, _, code := runCLI(t, t.TempDir(), "add", "myserver")
	if code == 0 {
		t.Error("add with no URL or command should exit non-zero")
	}
}

func TestIntegrationCLI_add_Header(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	_, _, code := runCLI(t, cfg, "add", "myserver", "--url", "http://example.com/mcp",
		"--header", "Authorization=Bearer tok", "--header", "X-Custom=val", "--no-connect")
	if code != 0 {
		t.Fatalf("add --header should exit 0, got %d", code)
	}
	data := testutil.ReadFile(t, filepath.Join(cfg, "servers", "myserver.yaml"))
	if !strings.Contains(string(data), "Authorization") || !strings.Contains(string(data), "X-Custom") {
		t.Errorf("server YAML should contain headers, got: %s", data)
	}
}

func TestIntegrationCLI_init_fromClaudeCodeImportsOnlyUserServers(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CODEX_HOME", "")
	cfg := t.TempDir()
	server := map[string]any{
		"command": "npx",
		"args":    []string{"-y", "@modelcontextprotocol/server-filesystem", "/tmp"},
	}
	path := writeClaudeCodeConfig(t, map[string]any{"user-server": server}, map[string]any{"project-server": server})
	_, _, code := runCLI(t, cfg, "init", "--from", path)
	if code != 0 {
		t.Fatalf("init --from (Claude Code format) should exit 0, got %d", code)
	}
	if _, err := os.Stat(filepath.Join(cfg, "servers", "user-server.yaml")); err != nil {
		t.Errorf("expected user-server.yaml to exist: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cfg, "servers", "project-server.yaml")); !os.IsNotExist(err) {
		t.Errorf("project-server.yaml was imported (stat err %v); project servers stay with their project", err)
	}
}

func TestIntegrationCLI_configFlagMayFollowSubcommand(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	runCLI(t, cfg, "add", "myserver", "--url", "http://example.com/mcp", "--no-connect")

	cmd := exec.Command(miniBin, "rm", "myserver", "--config", cfg)
	var errOut strings.Builder
	cmd.Stderr = &errOut
	if err := cmd.Run(); err != nil {
		t.Fatalf("rm with trailing --config should exit 0: %v (stderr=%s)", err, errOut.String())
	}
	stdout, _, code := runCLI(t, cfg, "ls")
	if code != 0 || strings.Contains(stdout, "myserver") {
		t.Errorf("leading --config did not select %s: code=%d ls=%q", cfg, code, stdout)
	}
}

func TestIntegrationCLI_addHelp_ShowsFlags(t *testing.T) {
	t.Parallel()
	cmd := exec.Command(miniBin, "add", "--help")
	var out strings.Builder
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		t.Fatalf("add --help should exit 0: %v", err)
	}
	if !strings.Contains(out.String(), "--url") {
		t.Errorf("expected --url in `add --help` output, got: %q", out.String())
	}
}

func TestIntegrationCLI_rm_Server(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	runCLI(t, cfg, "add", "myserver", "--url", "http://example.com/mcp", "--no-connect")
	_, _, code := runCLI(t, cfg, "rm", "myserver")
	if code != 0 {
		t.Errorf("rm should exit 0, got %d", code)
	}
	stdout, _, _ := runCLI(t, cfg, "ls")
	if strings.Contains(stdout, "myserver") {
		t.Errorf("myserver should not appear in ls after rm, got: %q", stdout)
	}
}

func TestIntegrationCLI_rm_Nonexistent(t *testing.T) {
	t.Parallel()
	_, _, code := runCLI(t, t.TempDir(), "rm", "ghost")
	if code == 0 {
		t.Error("rm of nonexistent server should exit non-zero")
	}
}

func TestIntegrationCLI_status_Empty(t *testing.T) {
	t.Parallel()
	_, _, code := runCLI(t, t.TempDir(), "status")
	if code != 0 {
		t.Errorf("status with no servers should exit 0, got %d", code)
	}
}

func TestIntegrationCLI_status_LiveServer(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	dir := mockFixtureDir(t, map[string]string{
		"get_item":   `{"id":1}`,
		"list_items": `[]`,
	})
	writeFakeServer(t, cfg, fakeServerParams{ServerName: "svc", Fixtures: dir})

	stdout, _, code := runCLI(t, cfg, "status")
	if code != 0 {
		t.Errorf("status with reachable server should exit 0, got %d\nstdout: %s", code, stdout)
	}
	if !strings.Contains(stdout, "svc") {
		t.Errorf("expected server name in status output, got: %s", stdout)
	}
	if !strings.Contains(stdout, "ok") {
		t.Errorf("expected 'ok' status for live server, got: %s", stdout)
	}
}

func TestIntegrationCLI_status_Unreachable(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	configtest.WriteServer(t, cfg, config.ServerConfig{Name: "bad", Command: "/nonexistent_binary_xyz"})
	stdout, stderr, code := runCLI(t, cfg, "status")
	if code != 1 {
		t.Fatalf("status with unreachable server exited %d, want 1: stdout=%q stderr=%q", code, stdout, stderr)
	}
	if !strings.Contains(stdout, "error:") || !strings.Contains(stderr, "one or more servers are unhealthy") {
		t.Errorf("status output missing the server's error row or the summary: stdout=%q stderr=%q", stdout, stderr)
	}
}

func TestIntegrationCLI_status_aVariableThisTerminalLacks_saysHowToSupplyIt(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	configtest.WriteServer(t, cfg, config.ServerConfig{
		Name: "svc", Transport: "http", URL: "http://127.0.0.1:1/mcp",
		Headers: map[string]string{"Authorization": "Bearer ${MINI_TEST_NEVER_SET}"},
	})

	stdout, _, code := runCLI(t, cfg, "status")

	want := "export MINI_TEST_NEVER_SET and run `mini daemon restart`, or write it into " + config.ServerPath(
		cfg,
		"svc",
	)
	if code == 0 || !strings.Contains(stdout, want) {
		t.Errorf("status = exit %d, stdout:\n%s\nwant non-zero and svc's row ending %q", code, stdout, want)
	}
}

func TestIntegrationCLI_status_failsWhenAServersProjectionsFailToLoad(t *testing.T) {
	t.Parallel()
	const warning = "warning: trimming rules have a mistake; fix the get_item rule on line "
	disabled := false
	cases := map[string]struct {
		enabled *bool
		command string
		daemon  bool
		merged  bool
		wantRow string
	}{
		"running server":     {wantRow: "stdio      " + warning},
		"running mini":       {daemon: true, wantRow: "stdio      " + warning},
		"disabled server":    {enabled: &disabled, wantRow: "disabled; " + warning},
		"unreachable server": {command: "/no/such/server", wantRow: "no such file or directory; " + warning},
		"rule whose line isn't known": {
			merged:  true,
			wantRow: "fix the get_item rule in svc.yaml (to see why, run `mini test`)",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			cfg := shortConfigDir(t)
			writeFakeServer(
				t,
				cfg,
				fakeServerParams{
					ServerName: "svc",
					Fixtures:   mockFixtureDir(t, map[string]string{"get_item": `{"id":1}`}),
					Enabled:    tc.enabled,
				},
			)
			if tc.command != "" {
				configtest.WriteServer(t, cfg, config.ServerConfig{Name: "svc", Command: tc.command})
			}
			writeInvalidProjection(t, cfg, "svc")
			if tc.merged {
				configtest.WriteRawProjections(configtest.WriteRawProjectionsParams{
					T: t, Dir: cfg, ServerName: "svc", Projections: "<<: {get_item: {include_only: 5}}\n",
				})
			}
			if tc.daemon {
				startDaemon(t, cfg)
				waitForDaemonServersConnected(t, cfg)
			}

			stdout, _, code := runCLI(t, cfg, "status")

			fromDaemon := strings.Contains(stdout, "from the running mini")
			if code == 0 || !strings.Contains(stdout, tc.wantRow) || fromDaemon != tc.daemon {
				t.Errorf("status = exit %d, stdout %q; want non-zero and a row with %q", code, stdout, tc.wantRow)
			}
		})
	}
}

func TestIntegrationCLI_init_withoutATerminalOrFlagsWritesNothing(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CODEX_HOME", "")
	cfg := filepath.Join(t.TempDir(), "config")
	_, stderr, code := runCLI(t, cfg, "init")
	if code != 1 || !strings.Contains(stderr, "mini init --import") {
		t.Errorf("init without a terminal = exit %d, stderr %q; want 1 and the flags to use", code, stderr)
	}
	if _, err := os.Stat(cfg); !os.IsNotExist(err) {
		t.Errorf("config dir after a refused init: %v, want it not created", err)
	}
}

func TestIntegrationCLI_init_fromWithImportIsAUsageError(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CODEX_HOME", "")
	_, _, code := runCLI(t, t.TempDir(), "init", "--import", "--from", "cursor")
	if code != 2 {
		t.Errorf("init --import --from = exit %d, want 2", code)
	}
}

func TestIntegrationCLI_init_importWithAnUnreadableAgentConfigNamesItAndExits1(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", "")
	testutil.WriteFile(t, filepath.Join(home, ".claude.json"), `{"mcpServers":{"files":{"command":"files-server"}}}`)
	cursorPath := filepath.Join(home, ".cursor", "mcp.json")
	testutil.WriteFile(t, cursorPath, `{"mcpServers": {broken`)
	cfg := t.TempDir()

	stdout, _, code := runCLI(t, cfg, "init", "--import")

	if code != 1 || !strings.Contains(stdout, "Could not read Cursor's config ("+cursorPath+")") {
		t.Errorf("init --import = exit %d, stdout:\n%s\nwant 1 and Cursor's config named", code, stdout)
	}
	if _, err := os.Stat(filepath.Join(cfg, "servers", "files.yaml")); err != nil {
		t.Errorf("the readable agent's server wasn't imported: %v", err)
	}
}

func TestIntegrationCLI_init_fromAFileThatCantBeReadWritesNothing(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CODEX_HOME", "")
	cfg := filepath.Join(t.TempDir(), "config")

	_, stderr, code := runCLI(t, cfg, "init", "--from", filepath.Join(t.TempDir(), "missing.json"))

	if code != 1 || !strings.Contains(stderr, "missing.json") {
		t.Errorf("init --from a missing file = exit %d, stderr %q; want 1 and the file named", code, stderr)
	}
	if _, err := os.Stat(cfg); !os.IsNotExist(err) {
		t.Errorf("config dir after a failed --from: %v, want it not created", err)
	}
}

func TestIntegrationCLI_init_CreatesDirectories(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CODEX_HOME", "")
	cfg := t.TempDir()
	stdout, _, code := runCLI(t, cfg, "init", "--import")
	if code != 0 {
		t.Fatalf("init should exit 0, got %d", code)
	}
	for _, sub := range []string{"servers", "internal", "internal/responses"} {
		if _, err := os.Stat(filepath.Join(cfg, sub)); err != nil {
			t.Errorf("expected %s dir to exist after init: %v", sub, err)
		}
	}
	// Agents may start with a minimal PATH, so the command they are given names the binary by its full path.
	if want := "with the command: " + miniBin + " --config "; !strings.Contains(stdout, want) ||
		!strings.Contains(stdout, " connect\n") {
		t.Errorf("init output = %q, want the connect command starting %q", stdout, want)
	}
}

func TestIntegrationCLI_init_FromPath(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CODEX_HOME", "")
	claudePath := writeClaudeConfig(t, map[string]any{
		"command": "npx",
		"args":    []string{"-y", "@modelcontextprotocol/server-filesystem", "/tmp"},
	})
	cfg := t.TempDir()
	_, _, code := runCLI(t, cfg, "init", "--from", claudePath)
	if code != 0 {
		t.Fatalf("init --from PATH should exit 0, got %d", code)
	}
	if _, err := os.Stat(filepath.Join(cfg, "servers", "imported-server.yaml")); err != nil {
		t.Errorf("expected imported-server.yaml after init --from: %v", err)
	}
}

func TestIntegrationCLI_init_fromWithOAuthServer_listsTheLoginBeforeHowToConnect(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CODEX_HOME", "")
	claudePath := writeClaudeConfig(t, map[string]any{"type": "http", "url": "https://slack.com/mcp"})
	cfg := t.TempDir()
	stdout, _, code := runCLI(t, cfg, "init", "--from", claudePath)
	if code != 0 {
		t.Fatalf("init exit = %d, stdout:\n%s", code, stdout)
	}
	markers := []string{
		"These servers need one more step:",
		// The test binary is never the mini on PATH, so commands name it by its full path.
		"imported-server  needs a login, run: " + miniBin + " --config ",
		"login imported-server\n",
		"To use mini, add it to your agent as an MCP server",
	}
	last := -1
	for _, marker := range markers {
		i := strings.Index(stdout, marker)
		if i < 0 {
			t.Fatalf("stdout missing %q:\n%s", marker, stdout)
		}
		if i < last {
			t.Errorf("%q appears before the previous marker:\n%s", marker, stdout)
		}
		last = i
	}
}

func TestIntegrationCLI_cleanup_DeletesExpiredFiles(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	respDir := t.TempDir()
	fixtureConfig := config.DefaultConfig()
	fixtureConfig.ResponseDir = respDir
	fixtureConfig.ResponseTTL = "1h"
	configtest.WriteConfig(t, cfg, fixtureConfig)

	expiredPath := filepath.Join(respDir, responseFileName(time.Now().Add(-2*time.Hour)))
	testutil.WriteFile(t, expiredPath, `{}`)

	stdout, _, code := runCLI(t, cfg, "cleanup")
	if code != 0 {
		t.Errorf("cleanup should exit 0, got %d", code)
	}
	if _, err := os.Stat(expiredPath); !os.IsNotExist(err) {
		t.Errorf("expired file should be deleted; stdout: %s", stdout)
	}
}

func TestIntegrationCLI_cleanup_RetainsNonExpiredFiles(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	respDir := t.TempDir()
	fixtureConfig := config.DefaultConfig()
	fixtureConfig.ResponseDir = respDir
	fixtureConfig.ResponseTTL = "1h"
	configtest.WriteConfig(t, cfg, fixtureConfig)

	freshPath := filepath.Join(respDir, responseFileName(time.Now()))
	testutil.WriteFile(t, freshPath, `{}`)

	runCLI(t, cfg, "cleanup")
	if _, err := os.Stat(freshPath); err != nil {
		t.Error("non-expired file should not be deleted by cleanup")
	}
}

func TestIntegrationCLI_cleanup_Exits0(t *testing.T) {
	t.Parallel()
	_, _, code := runCLI(t, t.TempDir(), "cleanup")
	if code != 0 {
		t.Errorf("cleanup with no responses dir should exit 0, got %d", code)
	}
}

func TestIntegrationCLI_login_ServerNotFound(t *testing.T) {
	t.Parallel()
	_, _, code := runCLI(t, t.TempDir(), "login", "nonexistent")
	if code == 0 {
		t.Error("login for nonexistent server should exit non-zero")
	}
}

func TestIntegrationCLI_login_aServerWithoutABrowserLoginSaysSo(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	open := mcptest.NewHTTP(t, mcptest.Upstream{})
	runCLI(t, cfg, "add", "myserver", "--url", open.URL, "--no-connect")
	_, stderr, code := runCLI(t, cfg, "login", "myserver")
	if code == 0 || !strings.Contains(stderr, "doesn't log in through a browser") {
		t.Errorf("mini login = exit %d, %q; want it to fail saying myserver has no browser login", code, stderr)
	}
}

func TestIntegrationCLI_login_findsTheLoginOfAServerAddedWithoutConnecting(t *testing.T) {
	t.Parallel()
	cfg := oauthServerConfig(t)
	unprobed, err := config.LoadServer(cfg, "svc")
	if err != nil {
		t.Fatal(err)
	}
	configtest.WriteServer(t, cfg, config.ServerConfig{
		Name: "fresh", Transport: "http", URL: unprobed.URL,
	})

	mini := startMini(t, cfg, "login", "fresh")

	// The test's authorization server can't register mini, so the login stops after it starts.
	mini.waitForLine(t, "Logging in to fresh")
}

func TestIntegrationCLI_add_DetectsOAuthAndStartsAuthorization(t *testing.T) {
	t.Parallel()
	unauthorized := testutil.Serve(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("WWW-Authenticate", "Bearer")
		w.WriteHeader(http.StatusUnauthorized)
	})

	cfg := t.TempDir()
	fixtureConfig := config.DefaultConfig()
	fixtureConfig.DisableLoginBrowserOpen = true
	configtest.WriteConfig(t, cfg, fixtureConfig)

	stdout, _, code := runCLI(t, cfg, "add", "myserver", "--url", unauthorized.URL)
	if code != 0 {
		t.Errorf(
			"expected exit 0 even though auto-authorization can't complete against a loopback test server, got %d",
			code,
		)
	}
	if !strings.Contains(stdout, "needs a login") {
		t.Errorf("expected stdout to mention required OAuth authorization, got: %q", stdout)
	}
	if !strings.Contains(stdout, "To log in again, run:\n    mini login myserver") {
		t.Errorf("expected stdout to point at a manual retry after the automatic flow fails, got: %q", stdout)
	}

	if _, err := os.Stat(filepath.Join(cfg, "servers", "myserver.yaml")); err != nil {
		t.Fatalf("server YAML should exist: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cfg, "internal", "myserver.meta.json")); err != nil {
		t.Errorf("expected the oauth-detected marker to be written, got: %v", err)
	}
}

func writeClaudeConfig(t *testing.T, serverDef any) string {
	t.Helper()
	data, _ := json.Marshal(map[string]any{
		"mcpServers": map[string]any{"imported-server": serverDef},
	})
	path := filepath.Join(t.TempDir(), "claude.json")
	testutil.WriteFileBytes(t, path, data)
	return path
}

func writeClaudeCodeConfig(t *testing.T, userServers, projectServers map[string]any) string {
	t.Helper()
	data, _ := json.Marshal(map[string]any{
		"mcpServers": userServers,
		"projects": map[string]any{
			"/some/path": map[string]any{"mcpServers": projectServers},
		},
	})
	path := filepath.Join(t.TempDir(), "claude-code.json")
	testutil.WriteFileBytes(t, path, data)
	return path
}
