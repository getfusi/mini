//go:build integration

package main_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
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
