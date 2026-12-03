package daemon

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"syscall"
	"time"

	"golang.org/x/mod/semver"

	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/shellquote"
)

// Health is what /healthz answers. Version lets a newer mini replace one left running by an older
// binary, which would otherwise keep serving agents after an upgrade.
type Health struct {
	OK       bool   `json:"ok"`
	Sessions int    `json:"sessions"`
	Version  string `json:"version"`
}

var ErrNotRunning = errors.New("mini isn't running")

// UnhealthyError is a mini that answers its socket but not with a healthy status.
type UnhealthyError struct{ StatusCode int }

func (e *UnhealthyError) Error() string { return fmt.Sprintf("mini answered HTTP %d", e.StatusCode) }

func ReadHealth(configDir string) (Health, error) {
	resp, err := SocketClient(SocketPath(configDir), 2*time.Second).Get("http://localhost/healthz")
	if err != nil {
		return Health{}, ErrNotRunning
	}
	defer resp.Body.Close() //nolint:errcheck // the decoded health is all that's needed
	if resp.StatusCode != http.StatusOK {
		return Health{}, &UnhealthyError{StatusCode: resp.StatusCode}
	}
	var h Health
	if err := json.NewDecoder(resp.Body).Decode(&h); err != nil {
		return Health{}, fmt.Errorf("read mini's health: %w", err)
	}
	return h, nil
}

// ShouldReplace reports whether a mini built as client should replace the running one on its own:
// a daemon from before versions were reported, or an older release. Other differences, such as two
// dev builds, are left for "mini daemon restart", or two binaries sharing a config would take turns.
func ShouldReplace(running, client string) bool {
	return running == "" || IsNewerRelease(client, running)
}

// IsNewerRelease compares the leading releases of two versions, such as "v0.4.0 (abc1234)", and
// reports false when either isn't a release.
func IsNewerRelease(v, than string) bool {
	a, b := leadingRelease(v), leadingRelease(than)
	return semver.IsValid(a) && semver.IsValid(b) && semver.Compare(a, b) > 0
}

func leadingRelease(v string) string {
	release, _, _ := strings.Cut(v, " ")
	return release
}

// EnsureParams says which build is asking and how long stopping and starting may take.
type EnsureParams struct {
	Version      string
	StopTimeout  time.Duration
	StartTimeout time.Duration
	Clock        clock.Clock
}

// ErrNotReplaced is an outdated daemon that wouldn't stop; it keeps serving agents.
var ErrNotReplaced = errors.New("the running mini couldn't be replaced")

// EnsureCurrent starts mini, first replacing a running one that ShouldReplace allows. Health is
// read under the spawn lock: two connects that both saw an old daemon must not each stop the
// daemon the other just started.
func EnsureCurrent(configDir string, p EnsureParams) error {
	return withSpawnLock(configDir, func() error {
		h, err := ReadHealth(configDir)
		if err == nil && !ShouldReplace(h.Version, p.Version) {
			return nil
		}
		if err == nil {
			if stopErr := Stop(configDir, p.StopTimeout, p.Clock); stopErr != nil {
				return fmt.Errorf("%w: %w", ErrNotReplaced, stopErr)
			}
		}
		return spawnAndWait(configDir, p.StartTimeout, p.Clock)
	})
}

// Restart stops the running mini and starts this one, under the spawn lock so a connect waiting
// on it starts nothing of its own.
func Restart(configDir string, p EnsureParams) error {
	return withSpawnLock(configDir, func() error {
		if err := Stop(configDir, p.StopTimeout, p.Clock); err != nil {
			return err
		}
		return spawnAndWait(configDir, p.StartTimeout, p.Clock)
	})
}

// Stop asks the running mini to shut down and waits until its socket stops answering. Agents
// connected to it reconnect on their next request.
func Stop(configDir string, timeout time.Duration, c clock.Clock) error {
	pid, err := SocketOwnerPID(configDir)
	if errors.Is(err, ErrNotRunning) {
		return nil
	}
	if err == nil && (pid <= 0 || pid == os.Getpid()) {
		err = fmt.Errorf("the socket's owner is pid %d", pid)
	}
	if err != nil {
		return fmt.Errorf("mini can't tell which process serves %s (%w); stop it with: pkill -f %s",
			SocketPath(configDir), err, shellquote.Word("mini --config "+configDir+" daemon"))
	}
	if err := signalTerminate(pid); err != nil {
		return fmt.Errorf("stop mini (pid %d): %w", pid, err)
	}
	return waitUntil(func() bool { return !socketAnswers(configDir) }, waitParams{
		Timeout: timeout, Clock: c, Failure: fmt.Sprintf("mini (pid %d) didn't stop within %v", pid, timeout),
	})
}

func socketAnswers(configDir string) bool {
	_, err := SocketOwnerPID(configDir)
	return !errors.Is(err, ErrNotRunning)
}

func signalTerminate(pid int) error {
	proc, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	return proc.Signal(syscall.SIGTERM)
}
