package daemon_test

import (
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/daemon"
)

// oldDaemonEnv makes the test binary act as a daemon from before /healthz reported version and pid.
const oldDaemonEnv = "MINI_TEST_OLD_DAEMON_SOCKET"

func TestMain(m *testing.M) {
	if socket := os.Getenv(oldDaemonEnv); socket != "" {
		serveLikeAnOldDaemon(socket)
		return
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
		http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { //nolint:errcheck,gosec // test helper process
			w.Write([]byte(`{"ok":true,"sessions":1}`)) //nolint:errcheck
		}),
	)
}

func TestStop_stopsADaemonWhoseHealthNamesNoPid(t *testing.T) {
	requireUnixSocketsForStop(t)
	dir := shortConfigDir(t)
	if err := os.MkdirAll(filepath.Dir(daemon.SocketPath(dir)), 0o700); err != nil {
		t.Fatal(err)
	}
	old := exec.Command(os.Args[0], "-test.run=^$")
	old.Env = append(os.Environ(), oldDaemonEnv+"="+daemon.SocketPath(dir))
	if err := old.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- old.Wait() }()
	t.Cleanup(func() { old.Process.Kill() }) //nolint:errcheck
	waitRunning(t, dir)

	if err := daemon.Stop(dir, 5*time.Second, clock.System()); err != nil {
		t.Fatalf("Stop on a v0.3.0-style daemon = %v, want it stopped", err)
	}
	select {
	case <-exited:
	case <-time.After(5 * time.Second):
		t.Fatal("the old daemon's process is still running after Stop")
	}
}

func waitRunning(t *testing.T, dir string) {
	t.Helper()
	for range 100 {
		if daemon.Running(dir) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("helper daemon never answered")
}

func requireUnixSocketsForStop(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs Unix sockets")
	}
}
