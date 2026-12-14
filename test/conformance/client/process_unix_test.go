//go:build test && unix

package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A login's browser runs as mini's child; if it outlived a killed adapter it could hold the callback port.
func TestMiniCLI_run_cancelledAdapter_killsMiniAndItsChildren(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "child.pid")
	bin := filepath.Join(dir, "mini")
	script := "#!/bin/sh\nsleep 60 >/dev/null 2>&1 &\necho $! >" + shellQuote(pidFile) + "\nwait\n"
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil { //fileiolint:allow test setup
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan cliResult, 1)
	go func() { done <- miniCLI{ctx: ctx, bin: bin, configDir: dir}.run("login", serverName) }()
	child, err := strconv.Atoi(strings.TrimSpace(waitForFile(t, pidFile)))
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if result := <-done; result.err == nil {
		t.Fatal("run() succeeded after its context was cancelled")
	}
	if !processGone(child) {
		_ = syscall.Kill(child, syscall.SIGKILL) //nolint:errcheck // cleanup after the failure
		t.Fatalf("mini's child %d outlived the cancelled run", child)
	}
}

func processGone(pid int) bool {
	deadline := time.Now().Add(2 * time.Second) //nolint:clocklint // polls another process's exit
	for time.Now().Before(deadline) {           //nolint:clocklint // polls another process's exit
		if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return false
}
