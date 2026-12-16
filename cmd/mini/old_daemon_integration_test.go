//go:build integration

package main_test

import (
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/getfusi/mini/internal/daemon"
	"github.com/getfusi/mini/internal/testutil"
)

const oldDaemonEnv = "MINI_TEST_OLD_DAEMON_SOCKET"

func TestMain(m *testing.M) {
	if socket := os.Getenv(oldDaemonEnv); socket != "" {
		serveLikeAnOldDaemon(socket)
		return
	}
	// A race-built mini sleeps a second before every successful exit, as conformance's runner/command.go also avoids.
	if _, set := os.LookupEnv("GORACE"); !set {
		os.Setenv("GORACE", "atexit_sleep_ms=0") //nolint:errcheck // a failure only costs time
	}
	os.Exit(m.Run())
}

func serveLikeAnOldDaemon(socket string) {
	ln, err := net.Listen("unix", socket)
	if err != nil {
		os.Exit(3)
	}
	http.Serve(
		ln,
		http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { //nolint:errcheck,gosec // test helper
			w.Write([]byte(`{"ok":true,"sessions":1}`)) //nolint:errcheck
		}),
	)
}

func TestIntegrationCLI_connectReplacesADaemonFromBeforeVersions(t *testing.T) {
	t.Parallel()
	bin := miniBin(t)
	cfg := testutil.ShortTempDir(t)
	exited := startOldDaemon(t, cfg)
	t.Cleanup(func() { run(runParams{T: t, Bin: bin, ConfigDir: cfg, Args: []string{"daemon", "stop"}}) })

	connect := exec.Command(bin, "--config", cfg, "connect")
	connect.Stdin = strings.NewReader("")
	connect.Run() //nolint:errcheck // only the daemon it leaves behind matters

	select {
	case <-exited:
	case <-time.After(10 * time.Second):
		t.Fatal("connect left the old daemon running")
	}
	if out, _, _ := run(
		runParams{T: t, Bin: bin, ConfigDir: cfg, Args: []string{"daemon", "status"}},
	); !strings.HasPrefix(
		out,
		"daemon: running integration-test",
	) {
		t.Errorf("daemon status after connect = %q, want this build running", out)
	}
}

func startOldDaemon(t *testing.T, cfg string) <-chan error {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(daemon.SocketPath(cfg)), 0o700); err != nil {
		t.Fatal(err)
	}
	old := exec.Command(os.Args[0], "-test.run=^$")
	old.Env = append(os.Environ(), oldDaemonEnv+"="+daemon.SocketPath(cfg))
	if err := old.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { old.Process.Kill() }) //nolint:errcheck
	exited := make(chan error, 1)
	go func() { exited <- old.Wait() }()
	for range 100 {
		if daemon.Running(cfg) {
			return exited
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("the old daemon never answered")
	return nil
}
