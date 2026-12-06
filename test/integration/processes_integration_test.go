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

// daemonConfigs holds every config dir a test may have started a daemon for. mini auth, add,
// config and connect start one detached, in a session of its own, so it outlives the test binary
// unless a cleanup, or the sweep in TestMain, stops it.
var daemonConfigs sync.Map // config dir → struct{}

// stopDaemonsAtCleanup must be called before the process that may start a daemon, so that its
// cleanup runs after that process's own: a connect still running would start the daemon again.
func stopDaemonsAtCleanup(t *testing.T, cfg string) {
	t.Helper()
	if cfg != "" {
		daemonConfigs.Store(cfg, struct{}{})
	}
	t.Cleanup(func() { stopDaemons(cfg) })
}

// stopDaemons asks each daemon serving cfg to shut down, as mini daemon stop does, so it stops
// its upstream servers too, and kills the ones still running after daemonStopTimeout.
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
		syscall.Kill(pid, sig) //nolint:errcheck // it may have exited since pgrep listed it
	}
}

// stopProcess stops a daemon the test started itself the way stopDaemons does, then reaps it.
func stopProcess(cmd *exec.Cmd) {
	exited := make(chan struct{})
	go func() {
		cmd.Wait() //nolint:errcheck // killed, or already waited for by the test
		close(exited)
	}()
	cmd.Process.Signal(syscall.SIGTERM) //nolint:errcheck // it may have exited already
	select {
	case <-exited:
	case <-time.After(daemonStopTimeout):
		cmd.Process.Kill() //nolint:errcheck
		<-exited
	}
}

// sweepDaemons kills every daemon a cleanup missed, says which and reports whether there were any.
func sweepDaemons() (leaked bool) {
	daemonConfigs.Range(func(key, _ any) bool {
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

// sweepBeforeTimeout stops the suite's mini processes in the seconds before -timeout panics, since
// a panicking test binary runs no cleanups. It keeps sweeping, because a connect still running
// starts its daemon again, and it terminates before it kills, so daemons stop their upstreams.
func sweepBeforeTimeout() {
	f := flag.Lookup("test.timeout")
	if f == nil {
		return
	}
	timeout, ok := f.Value.(flag.Getter).Get().(time.Duration)
	if !ok || timeout <= 10*time.Second {
		return
	}
	time.AfterFunc(timeout-3*time.Second, func() {
		fmt.Fprintln(os.Stderr, "the suite is about to time out; stopping its mini processes first")
		for start := time.Now(); ; time.Sleep(100 * time.Millisecond) {
			sig := syscall.SIGTERM
			if time.Since(start) > 1500*time.Millisecond {
				sig = syscall.SIGKILL
			}
			daemonConfigs.Range(func(key, _ any) bool {
				cfg, _ := key.(string)
				signalAll(pgrep("config "+cfg+" "), sig)
				return true
			})
		}
	})
}
