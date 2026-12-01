//go:build !windows

package daemon

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/testutil"
)

// A connect that read health before taking the spawn lock would stop the daemon another connect
// had just started while it waited; this one must re-read health once it holds the lock.
func TestEnsureCurrent_rereadsHealthAfterWaitingForTheSpawnLock(t *testing.T) {
	dir := testutil.ShortTempDir(t)
	var running atomic.Value
	running.Store("")
	serveHealth(t, dir, &running)
	release, err := acquireSpawnLock(dir)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		done <- EnsureCurrent(dir, EnsureParams{Version: "v0.4.0", StopTimeout: time.Second, StartTimeout: time.Second, Clock: clock.System()})
	}()
	time.Sleep(200 * time.Millisecond)
	running.Store("v0.4.0")
	release()

	if err := <-done; err != nil {
		t.Errorf("EnsureCurrent = %v, want it to keep the current daemon a concurrent connect started", err)
	}
}

func serveHealth(t *testing.T, dir string, version *atomic.Value) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(SocketPath(dir)), 0o700); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", SocketPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `{"ok":true,"sessions":0,"version":%q}`, version.Load()) //nolint:errcheck
	})}
	go srv.Serve(ln)                  //nolint:errcheck
	t.Cleanup(func() { srv.Close() }) //nolint:errcheck
}
