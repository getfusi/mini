package daemon

import (
	"errors"
	"net"
	"syscall"

	"github.com/getfusi/mini/internal/transport"
)

const (
	ServerToolsPath = "/server/tools"
	ServerCallPath  = "/server/call"
	CallNotSent     = "mini didn't send the call; try again"
)

type ServerRequest struct {
	CallFollows bool                      `json:"call_follows,omitempty"`
	Server      string                    `json:"server"`
	Settings    string                    `json:"settings"`
	Call        *transport.ToolCallParams `json:"call,omitempty"`
}

type ServerCallError struct {
	Message string `json:"message"`
	RPCCode int    `json:"rpc_code,omitempty"`
}

func IsDialError(err error) bool {
	if errors.Is(err, syscall.ECONNREFUSED) {
		return true
	}
	var opErr *net.OpError
	return errors.As(err, &opErr) && opErr.Op == "dial"
}
