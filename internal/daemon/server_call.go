package daemon

import "github.com/getfusi/mini/internal/transport"

const (
	ServerToolsPath = "/server/tools"
	ServerCallPath  = "/server/call"
	CallNotSent     = "mini didn't send the call; try again"
)

type ServerToolRequest struct {
	Server       string                    `json:"server"`
	SettingsHash string                    `json:"settings_hash"`
	StartServer  bool                      `json:"start_server,omitempty"`
	Call         *transport.ToolCallParams `json:"call,omitempty"`
}

type ServerCallError struct {
	Message string `json:"message"`
	RPCCode int    `json:"rpc_code,omitempty"`
}
