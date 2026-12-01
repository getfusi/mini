//go:build unix

package main

import (
	"context"
	"os/exec"
	"syscall"
)

// miniCommand runs mini in a process group of its own, and cancelling ctx kills the whole group, so a login's
// browser processes go with it and nothing outlives the adapter to hold the login callback port.
func miniCommand(ctx context.Context, bin string, args ...string) *exec.Cmd {
	command := exec.CommandContext(ctx, bin, args...)
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.Cancel = func() error { return syscall.Kill(-command.Process.Pid, syscall.SIGKILL) }
	return command
}
