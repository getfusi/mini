//go:build !darwin && !linux

package daemon

import "errors"

func peerPID(uintptr) (int, error) {
	return 0, errors.New("this system doesn't say which process owns a socket")
}
