//go:build integration

package main_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/testutil"
)

func miniBin(t *testing.T) string {
	t.Helper()
	return testutil.Binary(t, "MINI_BIN")
}

func run(params runParams) (stdout, stderr string, code int) {
	params.T.Helper()
	a := append([]string{"--config", params.ConfigDir}, params.Args...)
	cmd := exec.Command(params.Bin, a...)
	var outBuf, errBuf strings.Builder
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err := cmd.Run()
	stdout = outBuf.String()
	stderr = errBuf.String()
	code = 0
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			code = exit.ExitCode()
		} else {
			params.T.Fatalf("run %v: %v", params.Args, err)
		}
	}
	return
}

func TestIntegrationCLI_ls_empty(t *testing.T) {
	t.Parallel()
	bin := miniBin(t)
	cfg := t.TempDir()
	stdout, _, code := run(runParams{T: t, Bin: bin, ConfigDir: cfg, Args: []string{"ls"}})
	if code != 0 {
		t.Errorf("ls with empty config should exit 0, got %d", code)
	}
	if !strings.Contains(stdout, "no servers") {
		t.Errorf("expected 'no servers' in output, got: %q", stdout)
	}
}

func TestIntegrationCLI_add_and_ls(t *testing.T) {
	t.Parallel()
	bin := miniBin(t)
	cfg := t.TempDir()

	_, _, code := run(
		runParams{T: t, Bin: bin, ConfigDir: cfg, Args: []string{"add", "myserver", "--url", "http://localhost:9999"}},
	)
	if code != 0 {
		t.Fatalf("add should exit 0, got %d", code)
	}
	serverFile := filepath.Join(cfg, "servers", "myserver.yaml")
	if _, err := os.Stat(serverFile); err != nil {
		t.Errorf("expected servers/myserver.yaml to exist: %v", err)
	}
	checkLsContains(checkLsContainsParams{T: t, Bin: bin, Cfg: cfg, Want: []string{"myserver", "http"}})
}

func TestIntegrationCLI_add_preservesChildFlags(t *testing.T) {
	t.Parallel()
	bin := miniBin(t)
	cfg := t.TempDir()
	cmd := exec.Command(bin, "add", "svc", "--config", cfg, "--", "/usr/bin/printf", "-h", "--config", "child-value")
	output, err := cmd.CombinedOutput()
	code := 0
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		code = exit.ExitCode()
	} else if err != nil {
		t.Fatalf("run add: %v", err)
	}
	if code != 0 {
		t.Fatalf("add exited %d: %s", code, output)
	}
	data := testutil.ReadFile(t, filepath.Join(cfg, "servers", "svc.yaml"))
	for _, want := range []string{"- -h", "- --config", "- child-value"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("server config %q does not contain %q", data, want)
		}
	}
}

func TestIntegrationCLI_configAfterSubcommandIsAccepted(t *testing.T) {
	t.Parallel()
	bin := miniBin(t)
	cfg := t.TempDir()
	stdout, stderr, code := run(
		runParams{T: t, Bin: bin, ConfigDir: t.TempDir(), Args: []string{"ls", "--config", cfg}},
	)
	if code != 0 || !strings.Contains(stdout, "no servers") {
		t.Fatalf("ls exited %d: stdout=%q stderr=%q", code, stdout, stderr)
	}
}

func TestIntegrationCLI_addRequiresDashBeforeStdioCommand(t *testing.T) {
	t.Parallel()
	bin := miniBin(t)
	_, stderr, code := run(
		runParams{T: t, Bin: bin, ConfigDir: t.TempDir(), Args: []string{"add", "svc", "printf", "hello"}},
	)
	if code != 2 || !strings.Contains(stderr, "the command that starts it after --") {
		t.Fatalf("add exited %d: %s", code, stderr)
	}
}

func checkLsContains(params checkLsContainsParams) {
	params.T.Helper()
	stdout, _, code := run(runParams{T: params.T, Bin: params.Bin, ConfigDir: params.Cfg, Args: []string{"ls"}})
	if code != 0 {
		params.T.Errorf("ls should exit 0, got %d", code)
	}
	for _, s := range params.Want {
		if !strings.Contains(stdout, s) {
			params.T.Errorf("expected %q in ls output, got: %q", s, stdout)
		}
	}
}

func TestIntegrationCLI_rm(t *testing.T) {
	t.Parallel()
	bin := miniBin(t)
	cfg := t.TempDir()

	run(runParams{T: t, Bin: bin, ConfigDir: cfg, Args: []string{"add", "myserver", "--url", "http://localhost:9999"}})

	_, _, code := run(runParams{T: t, Bin: bin, ConfigDir: cfg, Args: []string{"rm", "myserver"}})
	if code != 0 {
		t.Errorf("rm should exit 0, got %d", code)
	}

	stdout, _, _ := run(runParams{T: t, Bin: bin, ConfigDir: cfg, Args: []string{"ls"}})
	if strings.Contains(stdout, "myserver") {
		t.Errorf("myserver should not appear in ls after rm, got: %q", stdout)
	}
}

func TestIntegrationCLI_rm_nonexistent(t *testing.T) {
	t.Parallel()
	bin := miniBin(t)
	cfg := t.TempDir()
	_, _, code := run(runParams{T: t, Bin: bin, ConfigDir: cfg, Args: []string{"rm", "ghost"}})
	if code == 0 {
		t.Error("rm of nonexistent server should exit non-zero")
	}
}

func TestIntegrationCLI_add_invalidName(t *testing.T) {
	t.Parallel()
	bin := miniBin(t)
	cfg := t.TempDir()
	_, stderr, code := run(
		runParams{T: t, Bin: bin, ConfigDir: cfg, Args: []string{"add", "bad/name", "--url", "http://localhost:9999"}},
	)
	if code == 0 {
		t.Error("add with invalid name should exit non-zero")
	}
	if !strings.Contains(stderr, "invalid server name") {
		t.Errorf("expected 'invalid server name' in stderr, got: %q", stderr)
	}
}

func TestIntegrationCLI_unknownCommand(t *testing.T) {
	t.Parallel()
	bin := miniBin(t)
	cfg := t.TempDir()
	_, _, code := run(runParams{T: t, Bin: bin, ConfigDir: cfg, Args: []string{"boguscommand"}})
	if code != 2 {
		t.Errorf("unknown command should exit 2, got %d", code)
	}
}

func TestIntegrationCLI_rm_missingName_exitsTwo(t *testing.T) {
	t.Parallel()
	bin := miniBin(t)
	cfg := t.TempDir()
	_, _, code := run(runParams{T: t, Bin: bin, ConfigDir: cfg, Args: []string{"rm"}})
	if code != 2 {
		t.Errorf("rm with no NAME should exit 2, got %d", code)
	}
}

func TestIntegrationCLI_login_missingName_exitsTwo(t *testing.T) {
	t.Parallel()
	bin := miniBin(t)
	cfg := t.TempDir()
	_, _, code := run(runParams{T: t, Bin: bin, ConfigDir: cfg, Args: []string{"login"}})
	if code != 2 {
		t.Errorf("login with no server name should exit 2, got %d", code)
	}
}

func TestIntegrationCLI_ls_tooManyArgs_exitsTwo(t *testing.T) {
	t.Parallel()
	bin := miniBin(t)
	cfg := t.TempDir()
	_, _, code := run(runParams{T: t, Bin: bin, ConfigDir: cfg, Args: []string{"ls", "a", "b", "c"}})
	if code != 2 {
		t.Errorf("ls with 3 args should exit 2, got %d", code)
	}
}

func TestIntegrationCLI_test_noServers(t *testing.T) {
	t.Parallel()
	bin := miniBin(t)
	cfg := t.TempDir()
	_, _, code := run(runParams{T: t, Bin: bin, ConfigDir: cfg, Args: []string{"test"}})
	if code != 0 {
		t.Errorf("test with no servers should exit 0, got %d", code)
	}
}

func TestIntegrationCLI_test_unreachableServer(t *testing.T) {
	t.Parallel()
	bin := miniBin(t)
	cfg := t.TempDir()

	run(runParams{T: t, Bin: bin, ConfigDir: cfg, Args: []string{"add", "dead", "--url", "http://127.0.0.1:19999"}})

	stdout, _, code := run(runParams{T: t, Bin: bin, ConfigDir: cfg, Args: []string{"test", "--timeout", "2s"}})
	if code == 0 {
		t.Error("test with unreachable server should exit non-zero")
	}
	if !strings.Contains(stdout, "FAIL") {
		t.Errorf("expected FAIL in output, got: %q", stdout)
	}
}

func TestIntegrationCLI_status_unreachableServer(t *testing.T) {
	t.Parallel()
	bin := miniBin(t)
	cfg := t.TempDir()
	run(runParams{T: t, Bin: bin, ConfigDir: cfg, Args: []string{"add", "dead", "--url", "http://127.0.0.1:19999"}})

	stdout, stderr, code := run(runParams{T: t, Bin: bin, ConfigDir: cfg, Args: []string{"status"}})
	if code != 1 {
		t.Fatalf("status with unreachable server exited %d, want 1: stdout=%q stderr=%q", code, stdout, stderr)
	}
	if !strings.Contains(stdout, "error:") || !strings.Contains(stderr, "one or more servers are unhealthy") {
		t.Fatalf("status output missing health row or summary: stdout=%q stderr=%q", stdout, stderr)
	}
}

func TestIntegrationCLI_init_createsStructure(t *testing.T) {
	bin := miniBin(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CODEX_HOME", "")
	cfg := t.TempDir()

	stdout, _, code := run(runParams{T: t, Bin: bin, ConfigDir: cfg, Args: []string{"init", "--import"}})
	if code != 0 {
		t.Errorf("init should exit 0, got %d", code)
	}

	for _, sub := range []string{"servers", "internal", "internal/responses"} {
		d := filepath.Join(cfg, sub)
		if _, err := os.Stat(d); err != nil {
			t.Errorf("expected %s dir to exist after init: %v", sub, err)
		}
	}

	// Agents may start with a minimal PATH, so the command they are given names the binary by its full path.
	if want := "with the command: " + bin + " --config "; !strings.Contains(stdout, want) ||
		!strings.Contains(stdout, " connect\n") {
		t.Errorf("init output = %q, want the connect command starting %q", stdout, want)
	}
}

func writeClaudeConfigFile(t *testing.T) string {
	t.Helper()
	claudeConfig := filepath.Join(t.TempDir(), "claude.json")
	claudeData, _ := json.Marshal(map[string]any{
		"mcpServers": map[string]any{
			"imported-server": map[string]any{
				"command": "npx",
				"args":    []string{"-y", "@modelcontextprotocol/server-filesystem", "/tmp"},
			},
		},
	})
	testutil.WriteFileBytes(t, claudeConfig, claudeData)
	return claudeConfig
}

func TestIntegrationCLI_init_importFromClaude(t *testing.T) {
	bin := miniBin(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CODEX_HOME", "")
	cfg := t.TempDir()
	claudeConfig := writeClaudeConfigFile(t)
	_, _, code := run(runParams{T: t, Bin: bin, ConfigDir: cfg, Args: []string{"init", "--from", claudeConfig}})
	if code != 0 {
		t.Errorf("init --from should exit 0, got %d", code)
	}
	serverFile := filepath.Join(cfg, "servers", "imported-server.yaml")
	if _, err := os.Stat(serverFile); err != nil {
		t.Errorf("expected imported-server.yaml to exist: %v", err)
	}
}

func TestIntegrationCLI_connect_badConfigServesOnDefaults(t *testing.T) {
	t.Parallel()
	bin := miniBin(t)
	cfg := t.TempDir()
	settings := filepath.Join(cfg, "config.yaml")
	testutil.WriteFile(t, settings, "not: valid: yaml: :::")

	_, stderr, code := run(runParams{T: t, Bin: bin, ConfigDir: cfg, Args: []string{"connect", "--standalone"}})

	if code != 0 {
		t.Errorf("connect with a broken config.yaml exited %d, want 0 so agents keep their servers\n%s", code, stderr)
	}
	if !strings.Contains(stderr, settings) || !strings.Contains(stderr, "default settings") {
		t.Errorf("stderr = %q, want the broken file's path and that mini uses the default settings", stderr)
	}
}

func TestIntegrationCLI_bareMini_printsHelpAndExitsZero(t *testing.T) {
	t.Parallel()
	bin := miniBin(t)
	cfg := t.TempDir()
	stdout, _, code := run(runParams{T: t, Bin: bin, ConfigDir: cfg, Args: nil})
	if code != 0 {
		t.Errorf("bare mini should exit 0, got %d", code)
	}
	if !strings.Contains(stdout, "connect") {
		t.Errorf("bare mini should print help mentioning connect, got: %q", stdout)
	}
}

func TestIntegrationCLI_cleanup_empty(t *testing.T) {
	t.Parallel()
	bin := miniBin(t)
	cfg := t.TempDir()
	_, _, code := run(runParams{T: t, Bin: bin, ConfigDir: cfg, Args: []string{"cleanup"}})
	if code != 0 {
		t.Errorf("cleanup with no response files should exit 0, got %d", code)
	}
}

func TestIntegrationCLI_daemon_status_noDaemon(t *testing.T) {
	t.Parallel()
	bin := miniBin(t)
	cfg := t.TempDir()
	stdout, _, code := run(runParams{T: t, Bin: bin, ConfigDir: cfg, Args: []string{"daemon", "status"}})
	if code != 0 {
		t.Errorf("daemon status should exit 0 even without running daemon, got %d", code)
	}
	if !strings.Contains(stdout, "not running") && !strings.Contains(stdout, "no daemon") {
		t.Errorf("expected 'not running' or similar in output, got: %q", stdout)
	}
}

func TestIntegrationCLI_add_withHeader(t *testing.T) {
	t.Parallel()
	bin := miniBin(t)
	cfg := t.TempDir()
	_, _, code := run(runParams{T: t, Bin: bin, ConfigDir: cfg, Args: []string{
		"add",
		"myserver",
		"--url",
		"http://example.com/mcp",
		"--header",
		"Authorization=Bearer tok123",
	}},
	)
	if code != 0 {
		t.Fatalf("add --header should exit 0, got %d", code)
	}
	data := testutil.ReadFile(t, filepath.Join(cfg, "servers", "myserver.yaml"))
	if !strings.Contains(string(data), "Authorization") {
		t.Errorf("server YAML should contain Authorization header, got: %s", data)
	}
}

func TestIntegrationCLI_add_stdioCommand(t *testing.T) {
	t.Parallel()
	bin := miniBin(t)
	cfg := t.TempDir()
	_, _, code := run(runParams{T: t, Bin: bin, ConfigDir: cfg, Args: []string{
		"add",
		"localserver",
		"--no-connect",
		"--",
		"npx",
		"-y",
		"@modelcontextprotocol/server-filesystem",
		"/tmp",
	}},
	)
	if code != 0 {
		t.Fatalf("add stdio command should exit 0, got %d", code)
	}
	data := testutil.ReadFile(t, filepath.Join(cfg, "servers", "localserver.yaml"))
	if !strings.Contains(string(data), "command") {
		t.Errorf("server YAML should contain command field, got: %s", data)
	}
}

var versionPattern = regexp.MustCompile(
	`^(dev|integration-test|[0-9a-f]{7}(\+dirty)?|v[0-9]+\.[0-9]+\.[0-9]+[^ ]* \([0-9a-f]{7}\))$`,
)

func TestIntegrationCLI_version(t *testing.T) {
	t.Parallel()
	bin := miniBin(t)
	cfg := t.TempDir()
	stdout, _, code := run(runParams{T: t, Bin: bin, ConfigDir: cfg, Args: []string{"version"}})
	if code != 0 {
		t.Fatalf("version should exit 0, got %d", code)
	}
	if !versionPattern.MatchString(strings.TrimSpace(stdout)) {
		t.Errorf("unexpected version output %q", stdout)
	}
}

func TestIntegrationCLI_version_flag(t *testing.T) {
	t.Parallel()
	bin := miniBin(t)

	cmd := exec.Command(bin, "--version")
	var out strings.Builder
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		t.Fatalf("--version should exit 0: %v", err)
	}
	if !versionPattern.MatchString(strings.TrimSpace(out.String())) {
		t.Errorf("unexpected version output %q", out.String())
	}
}

func TestIntegrationCLI_init_nullDeviceRejectedBeforeWriting(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	f, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	cfg := filepath.Join(t.TempDir(), "config")
	cmd := exec.Command(miniBin(t), "--config", cfg, "init")
	cmd.Stdin, cmd.Stdout = f, f
	var stderr strings.Builder
	cmd.Stderr = &stderr
	var exit *exec.ExitError
	if err := cmd.Run(); !errors.As(err, &exit) || exit.ExitCode() != 1 {
		t.Fatalf("init error = %v, want exit 1", err)
	}
	if !strings.Contains(stderr.String(), "needs a terminal") {
		t.Fatalf("missing terminal guidance: %s", stderr.String())
	}
	if _, err := os.Stat(cfg); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("init changed config before rejecting the terminal: %v", err)
	}
}

type runParams struct {
	T         *testing.T
	Bin       string
	ConfigDir string
	Args      []string
}

type checkLsContainsParams struct {
	T    *testing.T
	Bin  string
	Cfg  string
	Want []string
}

func TestIntegrationCLI_daemonRestartReplacesTheRunningMiniAndStopEndsIt(t *testing.T) {
	t.Parallel()
	bin := miniBin(t)
	cfg := testutil.ShortTempDir(t)
	t.Cleanup(func() { run(runParams{T: t, Bin: bin, ConfigDir: cfg, Args: []string{"daemon", "stop"}}) })
	statusOf := func() string {
		out, _, _ := run(runParams{T: t, Bin: bin, ConfigDir: cfg, Args: []string{"daemon", "status"}})
		return out
	}

	for i := range 2 {
		if out, stderr, code := run(
			runParams{T: t, Bin: bin, ConfigDir: cfg, Args: []string{"daemon", "restart"}},
		); code != 0 ||
			!strings.Contains(out, "restarted mini") {
			t.Fatalf("daemon restart #%d = (%q, %q, exit %d), want restarted mini", i+1, out, stderr, code)
		}
	}
	first := statusOf()
	run(runParams{T: t, Bin: bin, ConfigDir: cfg, Args: []string{"daemon", "restart"}})
	if second := statusOf(); second == first || !strings.Contains(second, "daemon: running") {
		t.Errorf("status after a restart = %q (before: %q), want a running mini with a new pid", second, first)
	}

	if out, _, code := run(
		runParams{T: t, Bin: bin, ConfigDir: cfg, Args: []string{"daemon", "stop"}},
	); code != 0 ||
		out != "stopped mini\n" {
		t.Errorf("daemon stop = (%q, exit %d), want stopped mini", out, code)
	}
	if out := statusOf(); out != "daemon: not running\n" {
		t.Errorf("status after stop = %q, want not running", out)
	}
}

func TestIntegrationCLI_callOnAServerNeedingSignInNamesTheLoginCommand(t *testing.T) {
	t.Parallel()
	bin := miniBin(t)
	cfg := t.TempDir()
	refusing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("WWW-Authenticate", `Bearer realm="OAuth"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(refusing.Close)
	run(
		runParams{
			T:         t,
			Bin:       bin,
			ConfigDir: cfg,
			Args:      []string{"add", "svc", "--url", refusing.URL + "/mcp", "--no-connect"},
		},
	)

	_, stderr, code := run(
		runParams{T: t, Bin: bin, ConfigDir: cfg, Args: []string{"call", "svc", "list_issues", "{}"}},
	)

	if code != 1 || !strings.Contains(stderr, "svc needs you to log in: run `mini login svc`") ||
		strings.Contains(stderr, "panic") {
		t.Errorf("call = (exit %d, %q), want exit 1 naming `mini login svc`", code, stderr)
	}
}
