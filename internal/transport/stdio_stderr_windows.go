//go:build windows

package transport

import (
	"os"
	"os/exec"
)

func startWithReadableStderr(cmd *exec.Cmd, _ *os.File) error {
	return cmd.Start() // Windows can't pass the process extra files
}
