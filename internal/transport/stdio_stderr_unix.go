//go:build unix

package transport

import (
	"os"
	"os/exec"
	"syscall"
)

func startWithReadableStderr(cmd *exec.Cmd, stderr *os.File) error {
	// Once mini exits, npx's next warning would find no reader and break its install, so the process holds one itself.
	cmd.ExtraFiles = []*os.File{stderr}
	if err := cmd.Start(); err != nil {
		return err
	}
	// Start made the pipe blocking, and Close can't end a blocked read.
	syscall.SetNonblock(int(stderr.Fd()), true) //nolint:errcheck // an open pipe can't refuse the flag
	return nil
}
