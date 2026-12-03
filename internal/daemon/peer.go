package daemon

import (
	"errors"
	"fmt"
	"net"
	"time"
)

// SocketOwnerPID asks the kernel which process serves the socket. Daemons from before /healthz
// reported a pid can only be stopped this way, and the kernel's answer can't be spoofed by a body.
func SocketOwnerPID(configDir string) (int, error) {
	conn, err := net.DialTimeout("unix", SocketPath(configDir), 2*time.Second)
	if err != nil {
		return 0, ErrNotRunning
	}
	defer conn.Close() //nolint:errcheck // only the peer's credentials were needed
	unixConn, ok := conn.(*net.UnixConn)
	if !ok {
		return 0, errors.New("mini's socket isn't a Unix socket")
	}
	raw, err := unixConn.SyscallConn()
	if err != nil {
		return 0, err
	}
	var pid int
	var pidErr error
	if err := raw.Control(func(fd uintptr) { pid, pidErr = peerPID(fd) }); err != nil {
		return 0, err
	}
	if pidErr != nil {
		return 0, fmt.Errorf("read the socket's owner: %w", pidErr)
	}
	return pid, nil
}
