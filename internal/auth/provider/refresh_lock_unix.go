//go:build !windows

package provider

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

func tryRefreshLock(f *os.File) (bool, error) {
	err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	if errors.Is(err, unix.EWOULDBLOCK) {
		return false, nil
	}
	return err == nil, err
}
