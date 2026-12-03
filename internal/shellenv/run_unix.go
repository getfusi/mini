//go:build !windows

package shellenv

import (
	"context"
	"os/exec"
	"syscall"
	"time"
)

func runShell(ctx context.Context, shell, script string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, shell, "-i", "-l", "-c", script)
	var out cappedBuffer
	cmd.Stdout = &out
	// With no controlling terminal an interactive profile can't prompt or stop the terminal mini runs
	// in, and killing the session's group also stops what the profile started.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	// A process the profile left running in the background can hold stdout open after the shell exits.
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	return out.Bytes(), err
}
