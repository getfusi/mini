//go:build integration

package integration_test

import (
	"flag"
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

const daemonStopTimeout = 5 * time.Second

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

func sweepBeforeTimeout() {
	f := flag.Lookup("test.timeout")
	if f == nil {
		return
	}
	timeout, ok := f.Value.(flag.Getter).Get().(time.Duration)
	if !ok || timeout <= 10*time.Second {
		return
	}
	time.AfterFunc(timeout-3*time.Second, func() { // a binary panicking on -timeout runs no cleanups
		fmt.Fprintln(os.Stderr, "the suite is about to time out; stopping its mini processes first")
		for start := time.Now(); ; time.Sleep(100 * time.Millisecond) {
			sig := syscall.SIGTERM
			if time.Since(start) > 1500*time.Millisecond {
				sig = syscall.SIGKILL
			}
			configDirsWithDaemons.Range(func(key, _ any) bool {
				cfg, _ := key.(string)
				signalAll(pgrep("config "+cfg+" "), sig)
				return true
			})
		}
	})
}
