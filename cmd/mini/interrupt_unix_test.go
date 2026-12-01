//go:build test && unix

package main

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
	"testing"
)

const dieOfInterruptChild = "MINI_TEST_DIE_OF_INTERRUPT"

// A shell that runs a command in the background starts it with SIGINT ignored, and Ctrl-C must still end the login.
func TestDieOfInterrupt_exitsEvenWhenInterruptWasIgnoredAtStart(t *testing.T) {
	if os.Getenv(dieOfInterruptChild) != "" {
		dieOfInterrupt()
		os.Exit(3)
	}
	cmd := exec.Command("sh", "-c", `trap "" INT; exec "$0" "$@"`, os.Args[0],
		"-test.run=^TestDieOfInterrupt_exitsEvenWhenInterruptWasIgnoredAtStart$")
	cmd.Env = append(os.Environ(), dieOfInterruptChild+"=1")

	err := cmd.Run()

	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		t.Fatalf("child = %v, want it to exit 130", err)
	}
	status, _ := exit.Sys().(syscall.WaitStatus)
	diedOfInterrupt := status.Signaled() && status.Signal() == syscall.SIGINT
	if exit.ExitCode() != 130 && !diedOfInterrupt {
		t.Errorf("child exited %d (%v); want 130 or death by SIGINT", exit.ExitCode(), status)
	}
}
