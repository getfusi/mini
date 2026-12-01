// Package daemon provides helpers for detecting, starting, and communicating
// with a running mini daemon process.
package daemon

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/getfusi/mini/internal/clock"
)

func SocketPath(configDir string) string {
	return filepath.Join(configDir, "internal", "daemon", "daemon.sock")
}

func LogPath(configDir string) string {
	return filepath.Join(configDir, "internal", "daemon", "daemon.log")
}

// sun_path caps Unix socket paths at 104 bytes on macOS, 108 on Linux; 100 stays under both.
const maxSocketPathLen = 100

var ErrSocketPathTooLong = errors.New("mini's socket path is too long")

func CheckSocketPath(configDir string) error {
	if p := SocketPath(configDir); len(p) > maxSocketPathLen {
		return fmt.Errorf(
			"%w (%d > %d bytes): %s — use a shorter --config directory",
			ErrSocketPathTooLong,
			len(p),
			maxSocketPathLen,
			p,
		)
	}
	return nil
}

func Running(configDir string) bool {
	return SocketHealthy(SocketPath(configDir))
}

func SocketHealthy(socket string) bool {
	resp, err := SocketClient(socket, 2*time.Second).Get("http://localhost/healthz")
	if err != nil {
		return false
	}
	resp.Body.Close() //nolint:errcheck // the health status is already captured; Close only releases the response stream
	return resp.StatusCode == http.StatusOK
}

func SocketClient(socket string, timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, Transport: socketTransport(socket)}
}

func socketTransport(socket string) *http.Transport {
	return &http.Transport{
		// Keep-alive is off because of a race we can't detect reliably. Go reuses connections by
		// default; when the daemon exits, the next request can go out on a dead pooled connection
		// and fail with "server closed idle connection". We can't retry it: it's a POST that may
		// have reached the daemon, so a retry could run a tool call twice, and the error isn't
		// exported, so telling this case apart means matching its text.
		// So every request dials the socket instead. That costs tens of microseconds, and an exited
		// daemon then fails at dial, before anything is sent, which is safe to retry.
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			// network and address come from the request URL; ignored because the daemon listens on a Unix socket
			return (&net.Dialer{}).DialContext(ctx, "unix", socket)
		},
	}
}

func Start(configDir string, timeout time.Duration, clock clock.Clock) error {
	return withSpawnLock(configDir, func() error {
		if Running(configDir) {
			return nil
		}
		return spawnAndWait(configDir, timeout, clock)
	})
}

// withSpawnLock runs fn holding the spawn lock, so each decision to stop or start a daemon sees
// what earlier lock holders left running.
func withSpawnLock(configDir string, fn func() error) error {
	release, err := acquireSpawnLock(configDir)
	if err != nil {
		return fmt.Errorf("acquire daemon spawn lock: %w", err)
	}
	defer release()
	return fn()
}

func spawnAndWait(configDir string, timeout time.Duration, clock clock.Clock) error {
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("find executable: %w", err)
	}
	if err := spawnDaemon(exe, configDir); err != nil {
		return err
	}
	return waitForDaemon(configDir, timeout, clock)
}

func spawnDaemon(exe, configDir string) error {
	cmd := exec.Command(exe, "--config", configDir, "daemon")
	detachFromTerminal(cmd)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start daemon: %w", err)
	}
	return nil
}

func waitForDaemon(configDir string, timeout time.Duration, clock clock.Clock) error {
	return waitUntil(func() bool { return Running(configDir) }, waitParams{
		Timeout: timeout, Clock: clock, Failure: fmt.Sprintf("daemon did not start within %v", timeout),
	})
}

type waitParams struct {
	Timeout time.Duration
	Clock   clock.Clock
	Failure string
}

func waitUntil(done func() bool, p waitParams) error {
	deadline := p.Clock.NewTimer(p.Timeout)
	defer deadline.Stop()
	for {
		if done() {
			return nil
		}
		sleep := p.Clock.NewTimer(100 * time.Millisecond)
		select {
		case <-sleep.Chan():
		case <-deadline.Chan():
			sleep.Stop()
			return errors.New(p.Failure)
		}
	}
}
