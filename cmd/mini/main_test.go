package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/getfusi/mini/internal/daemon"
	"github.com/getfusi/mini/internal/testutil"
	"github.com/getfusi/mini/internal/version"
)

func shortConfigDir(t *testing.T) string { return testutil.ShortTempDir(t) }

func socketHealthServer(t *testing.T, dir, body string) {
	t.Helper()
	sp := daemon.SocketPath(dir)
	if err := os.MkdirAll(filepath.Dir(sp), 0o700); err != nil {
		t.Fatalf("mkdir socket directory: %v", err)
	}
	ln, err := net.Listen("unix", sp)
	if err != nil {
		t.Fatalf("listen unix: %v", err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, body)
	})
	srv := &http.Server{Handler: mux}
	go srv.Serve(ln)                  //nolint:errcheck
	t.Cleanup(func() { srv.Close() }) //nolint:errcheck
}

func TestRunDaemonStatusNotRunning(t *testing.T) {
	var err error
	out := testutil.CaptureStdout(t, func() { err = runDaemonStatus(shortConfigDir(t)) })
	if err != nil {
		t.Fatalf("runDaemonStatus() error = %v", err)
	}
	if out != "daemon: not running\n" {
		t.Fatalf("stdout = %q, want not running message", out)
	}
}

func TestRunDaemonStatusRunning(t *testing.T) {
	dir := shortConfigDir(t)
	socketHealthServer(t, dir, `{"ok":true,"sessions":2,"version":"v0.1.0"}`)

	var err error
	out := testutil.CaptureStdout(t, func() { err = runDaemonStatus(dir) })
	if err != nil {
		t.Fatalf("runDaemonStatus() error = %v", err)
	}
	if !strings.Contains(out, "daemon: running") {
		t.Fatalf("expected running message, got %q", out)
	}
	want := fmt.Sprintf(
		"daemon: running v0.1.0 (pid %d), 2 agent sessions\nthis mini is %s; run `mini daemon restart` to switch your agents to it\n",
		os.Getpid(),
		version.Version,
	)
	if out != want {
		t.Fatalf("status = %q, want %q: the version, the socket owner's pid, sessions, and how to switch", out, want)
	}
}

func TestRunDaemonStatusDoesNotSuggestDowngradingANewerRelease(t *testing.T) {
	dir := shortConfigDir(t)
	socketHealthServer(t, dir, `{"ok":true,"sessions":0,"version":"v0.5.0 (abc1234)"}`)
	built := version.Version
	version.Version = "v0.4.0"
	t.Cleanup(func() { version.Version = built })
	out := testutil.CaptureStdout(t, func() { runDaemonStatus(dir) }) //nolint:errcheck
	if strings.Contains(out, "restart") {
		t.Fatalf("status = %q, want no restart suggested when it would replace a newer release", out)
	}
}

func TestRunDaemonStatusNamesADaemonFromBeforeVersions(t *testing.T) {
	dir := shortConfigDir(t)
	socketHealthServer(t, dir, `{"ok":true,"sessions":1}`)
	out := testutil.CaptureStdout(t, func() { runDaemonStatus(dir) }) //nolint:errcheck
	if !strings.HasPrefix(out, "daemon: running an older version (pid ") ||
		!strings.Contains(out, "mini daemon restart") {
		t.Fatalf("status = %q, want an older version named and the restart command", out)
	}
}

func TestRunDaemonStatusStaleSocket(t *testing.T) {
	dir := shortConfigDir(t)
	sp := daemon.SocketPath(dir)
	testutil.WriteFile(t, sp, "")
	var err error
	out := testutil.CaptureStdout(t, func() { err = runDaemonStatus(dir) })
	if err != nil {
		t.Fatalf("runDaemonStatus() error = %v", err)
	}
	if out != "daemon: not running\n" {
		t.Fatalf("stale socket should read as not running, got %q", out)
	}
}

func TestRunDaemonStatusRejectsAHealthItCannotRead(t *testing.T) {
	dir := shortConfigDir(t)
	socketHealthServer(t, dir, `{"ok":tr`)
	var err error
	out := testutil.CaptureStdout(t, func() { err = runDaemonStatus(dir) })
	if err == nil || out != "" {
		t.Fatalf("runDaemonStatus = (%q, %v), want an error and nothing printed as status", out, err)
	}
}

func TestRunDaemonStatusReportsAnUnhealthyDaemon(t *testing.T) {
	dir := shortConfigDir(t)
	testutil.StartUnixServer(t, daemon.SocketPath(dir), func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	})
	var err error
	out := testutil.CaptureStdout(t, func() { err = runDaemonStatus(dir) })
	if err != nil || out != "daemon: unhealthy (HTTP 503); run `mini daemon restart`\n" {
		t.Fatalf("runDaemonStatus = (%q, %v), want the unhealthy status and the restart command", out, err)
	}
}

func hangingHTTPServer(t *testing.T) (*http.Server, string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	hung := make(chan struct{})
	t.Cleanup(func() { close(hung) })
	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			<-hung
		}),
	}
	go srv.Serve(ln) //nolint:errcheck
	return srv, "http://" + ln.Addr().String() + "/"
}

func TestDaemonShutdown_boundedContextUnblocksWithHungHandler(t *testing.T) {
	srv, url := hangingHTTPServer(t)

	go http.Get(url) //nolint:errcheck,noctx
	time.Sleep(20 * time.Millisecond)

	done := make(chan struct{})
	go func() {
		defer close(done)
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()
		srv.Shutdown(shutdownCtx) //nolint:errcheck
	}()

	testutil.WaitForReceive(t, done, "Shutdown to return at its deadline despite a hung handler")
}
