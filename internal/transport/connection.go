package transport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"syscall"
)

// MaxMessageBytes is the largest JSON-RPC message mini reads, from an upstream, the daemon or the agent.
const MaxMessageBytes = 64 << 20

// ConnectionError means the connection failed the call; the caller should open a new one.
type ConnectionError struct{ Err error }

func (e *ConnectionError) Error() string { return e.Err.Error() }
func (e *ConnectionError) Unwrap() error { return e.Err }

func IsConnectionError(err error) bool {
	var connectionErr *ConnectionError
	return errors.As(err, &connectionErr)
}

func IsDialError(err error) bool {
	if errors.Is(err, syscall.ECONNREFUSED) {
		return true
	}
	var opErr *net.OpError
	return errors.As(err, &opErr) && opErr.Op == "dial"
}

// ToolDefinition follows the MCP Tool schema:
// https://github.com/modelcontextprotocol/modelcontextprotocol/blob/main/schema/2025-11-25/schema.json
type ToolDefinition struct {
	Name         string          `json:"name"`
	Description  string          `json:"description"`
	InputSchema  json.RawMessage `json:"inputSchema,omitempty"`
	Annotations  json.RawMessage `json:"annotations,omitempty"`
	Title        json.RawMessage `json:"title,omitempty"`
	OutputSchema json.RawMessage `json:"outputSchema,omitempty"`
	Meta         json.RawMessage `json:"_meta,omitempty"`
	Icons        json.RawMessage `json:"icons,omitempty"`
	Execution    json.RawMessage `json:"execution,omitempty"`
}

func (def ToolDefinition) ToMap() (map[string]any, error) {
	raw, err := json.Marshal(def)
	if err != nil {
		return nil, fmt.Errorf("encode tool definition: %w", err)
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var m map[string]any
	if err := decoder.Decode(&m); err != nil {
		return nil, fmt.Errorf("decode tool definition: %w", err)
	}
	return m, nil
}

// Connection abstracts a connection to an upstream MCP server.
type Connection interface {
	Call(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error)
	ListTools(ctx context.Context) (ToolList, error)
	// Close on stdio kills the subprocess and fails calls in flight; on HTTP it stops only the notification
	// listener, and calls in flight run to completion.
	Close() error
}

// NotificationSource is implemented by transports that can receive
// server-initiated JSON-RPC notifications.
type NotificationSource interface {
	// SetNotificationHandler's handler may run on a goroutine that Close waits for: it must not wait on a lock
	// held by whoever calls Close.
	SetNotificationHandler(func(Notification))
}
