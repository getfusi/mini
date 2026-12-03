//go:build integration

package integration_test

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
	"github.com/getfusi/mini/internal/testutil"
)

const shellTokenVar = "MINI_TEST_SHELL_TOKEN"

func dockAppEnv(t *testing.T, profile string) []string {
	t.Helper()
	home := t.TempDir()
	shell := filepath.Join(home, "fake-login-shell")
	testutil.WriteFile(t, shell, "#!/bin/sh\n"+profile+"\n"+`[ "$1 $2 $3" = "-i -l -c" ] || exit 64`+"\neval \"$4\"\n")
	if err := os.Chmod(shell, 0o700); err != nil {
		t.Fatal(err)
	}
	return []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "SHELL=" + shell}
}

func writeShellTokenServers(t *testing.T, cfg string) {
	t.Helper()
	dir := mockFixtureDir(t, map[string]string{"get_item": `{"id":1}`})
	mine := fakeServerConfig(fakeServerParams{ServerName: "mine", Fixtures: dir})
	mine.Env = []string{shellTokenVar + "=${" + shellTokenVar + "}"}
	configtest.WriteServer(t, cfg, mine)
	configtest.WriteServer(t, cfg, config.ServerConfig{
		Name: "agents", Transport: "http", URL: "https://mcp.example.com/mcp", AgentAdded: true,
		Headers: map[string]string{"Authorization": "Bearer ${" + shellTokenVar + "}"},
	})
}

func startDaemonWithEnv(t *testing.T, cfg string, env []string) {
	t.Helper()
	cmd := exec.Command(miniBin, "--config", cfg, "daemon")
	cmd.Env, cmd.Stdout, cmd.Stderr = env, io.Discard, io.Discard
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cmd.Process.Kill() //nolint:errcheck
		cmd.Wait()         //nolint:errcheck
		reapDaemons(cfg)
	})
	deadline := time.Now().Add(20 * time.Second)
	for !daemonHealthy(cfg) {
		if time.Now().After(deadline) {
			t.Fatal("daemon did not become healthy within 20s")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func settledStatusLine(t *testing.T, cfg, server string) string {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		stdout, _, _ := runCLI(t, cfg, "status")
		for line := range strings.Lines(stdout) {
			if strings.HasPrefix(line, server+" ") &&
				(time.Now().After(deadline) || !strings.Contains(line, "connect")) {
				return line
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("mini status has no row for %s:\n%s", server, stdout)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func TestIntegrationShellEnv_DaemonReadsAMissingVariableFromTheShellProfile(t *testing.T) {
	t.Parallel()
	cfg := shortConfigDir(t)
	writeShellTokenServers(t, cfg)

	startDaemonWithEnv(t, cfg, dockAppEnv(t, `echo "profile noise"; export `+shellTokenVar+`=synthetic-token`))

	if line := settledStatusLine(t, cfg, "mine"); !strings.Contains(line, " ok ") {
		t.Errorf("mine: %q, want ok with the variable read from the shell profile", line)
	}
	if line := settledStatusLine(t, cfg, "agents"); !strings.Contains(line, "needs "+shellTokenVar) {
		t.Errorf(
			"agents: %q, want it to need %s: an agent-added server gets nothing from the shell",
			line,
			shellTokenVar,
		)
	}
}

func TestIntegrationShellEnv_HangingProfileTimesOutAndSaysSo(t *testing.T) {
	t.Parallel()
	cfg := shortConfigDir(t)
	writeShellTokenServers(t, cfg)

	startDaemonWithEnv(t, cfg, dockAppEnv(t, "sleep 3600 & wait"))

	line := settledStatusLine(t, cfg, "mine")
	for _, want := range []string{"needs " + shellTokenVar, "mini daemon restart", "timed out after 10s"} {
		if !strings.Contains(line, want) {
			t.Errorf("mine: %q, want it to contain %q", line, want)
		}
	}
}
