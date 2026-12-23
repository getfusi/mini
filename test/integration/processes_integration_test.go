//go:build integration

package integration_test

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

const (
	daemonHTTPDrainMax = 5 * time.Second
	upstreamStopMax    = (2 + 3) * time.Second
	daemonStopTimeout  = daemonHTTPDrainMax + upstreamStopMax + 2*time.Second
)

var configDirsWithDaemons sync.Map

// Call before starting mini: cleanups run in reverse order, and a connect still running would respawn the daemon.
func stopDaemonsAtCleanup(t *testing.T, cfg string) {
	t.Helper()
	if cfg != "" {
		configDirsWithDaemons.Store(cfg, struct{}{})
	}
	t.Cleanup(func() { stopDaemons(cfg) })
}

func stopDaemons(cfg string) {
	pids := daemonPIDs(cfg)
	signalAll(pids, syscall.SIGTERM)
	for deadline := time.Now().Add(daemonStopTimeout); len(pids) > 0 && time.Now().Before(deadline); {
		time.Sleep(20 * time.Millisecond)
		pids = daemonPIDs(cfg)
	}
	signalAll(pids, syscall.SIGKILL)
}

func daemonPIDs(cfg string) []int {
	if cfg == "" {
		return nil // pgrep would match every mini daemon on the machine
	}
	// Proxy processes carry "<cfg> connect", so matching "<cfg> daemon" counts only daemons.
	return pgrep(cfg + " daemon")
}

func pgrep(pattern string) []int {
	out, err := exec.Command("pgrep", "-f", pattern).Output()
	if err != nil {
		return nil // pgrep exits 1 when nothing matches
	}
	var pids []int
	for _, s := range strings.Fields(string(out)) {
		if pid, err := strconv.Atoi(s); err == nil {
			pids = append(pids, pid)
		}
	}
	return pids
}

func signalAll(pids []int, sig syscall.Signal) {
	for _, pid := range pids {
		syscall.Kill(pid, sig) //nolint:errcheck
	}
}

func stopDaemonProcess(cmd *exec.Cmd) {
	exited := make(chan struct{})
	go func() {
		cmd.Wait() //nolint:errcheck
		close(exited)
	}()
	cmd.Process.Signal(syscall.SIGTERM) //nolint:errcheck
	select {
	case <-exited:
	case <-time.After(daemonStopTimeout):
		cmd.Process.Kill() //nolint:errcheck
		<-exited
	}
}

func killLeakedDaemons() (leaked bool) {
	configDirsWithDaemons.Range(func(key, _ any) bool {
		cfg, _ := key.(string)
		if pids := daemonPIDs(cfg); len(pids) > 0 {
			fmt.Fprintf(os.Stderr, "killing %d mini daemon(s) for %s that outlived their test\n", len(pids), cfg)
			signalAll(pids, syscall.SIGKILL)
			leaked = true
		}
		return true
	})
	return leaked
}

type runningMini struct {
	lines  <-chan string
	stderr *syncBuffer
	exited func() error
}

func startMini(t *testing.T, cfg string, args ...string) runningMini {
	t.Helper()
	stopDaemonsAtCleanup(t, cfg)
	cmd := exec.Command(miniBin, append([]string{"--config", cfg}, args...)...)
	stderr := &syncBuffer{}
	cmd.Stderr = stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := sync.OnceValue(cmd.Wait)
	t.Cleanup(func() {
		cmd.Process.Kill() //nolint:errcheck // it has exited unless the test failed first
		exited()           //nolint:errcheck
	})
	lines := make(chan string, 16)
	go func() {
		defer close(lines)
		for scanner := bufio.NewScanner(stdout); scanner.Scan(); {
			lines <- scanner.Text()
		}
	}()
	return runningMini{lines: lines, stderr: stderr, exited: exited}
}

func (m runningMini) waitForLine(t *testing.T, prefix string) string {
	t.Helper()
	timeout := time.After(30 * time.Second)
	for {
		select {
		case line, open := <-m.lines:
			if !open {
				t.Fatalf("mini's output ended before a line starting %q: it exited with %s and stderr:\n%s",
					prefix, m.exitStatus(), m.stderr.String())
			}
			if strings.HasPrefix(line, prefix) {
				return line
			}
		case <-timeout:
			t.Fatalf("no output line starting %q within 30s; mini's stderr so far:\n%s", prefix, m.stderr.String())
		}
	}
}

func (m runningMini) exitStatus() string {
	if err := m.exited(); err != nil {
		return err.Error()
	}
	return "exit status 0"
}
