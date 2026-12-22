//go:build unix

package transport

import (
	"os"
	"os/exec"
	"syscall"
)

func startWithReadableStderr(cmd *exec.Cmd, stderr *os.File) error {
	// npx breaks its install when a warning finds no reader once mini has exited, so the process holds one itself.
	cmd.ExtraFiles = []*os.File{stderr}
	if err := cmd.Start(); err != nil {
		return err
	}
	//nolint:errcheck // Start made the pipe blocking, and Close can't end a blocked read; the flag can't be refused here
	syscall.SetNonblock(int(stderr.Fd()), true)
	return nil
}
