package invoke

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/getfusi/mini/internal/config"
)

// ToolCall names one tool call for the tool_timeout rule.
type ToolCall struct {
	Server    config.ServerConfig
	ConfigDir string
	Tool      string
}

// WithinToolTimeout runs call under the server's tool_timeout, and names that setting when the call runs out of time.
func WithinToolTimeout(
	ctx context.Context,
	c ToolCall,
	call func(context.Context) (json.RawMessage, error),
) (json.RawMessage, error) {
	limit, bounded := c.Server.ToolCallLimit()
	if !bounded {
		return call(ctx)
	}
	callCtx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	raw, err := call(callCtx)
	if err != nil && ctx.Err() == nil && errors.Is(callCtx.Err(), context.DeadlineExceeded) {
		return raw, &toolTimeoutError{call: c, limit: limit}
	}
	return raw, err
}

// WithinStartTimeout runs start, which gets a command server ready for one call, under the server's handshake_timeout.
// The limit also covers waiting while another call starts the server. With handshake_timeout "0", tool_timeout limits
// it, so a server stuck starting can't hold the call forever.
func WithinStartTimeout(ctx context.Context, c ToolCall, start func(context.Context) error) error {
	limit, bounded := handshakeTimeout(c.Server.HandshakeTimeout)
	if !bounded {
		_, err := WithinToolTimeout(ctx, c, func(ctx context.Context) (json.RawMessage, error) {
			return nil, start(ctx)
		})
		return err
	}
	startCtx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	err := start(startCtx)
	if err != nil && ctx.Err() == nil && startCtx.Err() != nil {
		p := DialParams{Server: c.Server, ConfigDir: c.ConfigDir}
		return fmt.Errorf("connect to %s: %w", c.Server.Name, handshakeTimeoutError(limit, p, err))
	}
	return err
}

type toolTimeoutError struct {
	call  ToolCall
	limit time.Duration
}

func (e *toolTimeoutError) Error() string {
	name := e.call.Server.Name
	limit := cmp.Or(e.call.Server.ToolTimeout, e.limit.String())
	return fmt.Sprintf(
		"%s's %s didn't finish within tool_timeout (%s); raise tool_timeout in %s to allow longer",
		name, e.call.Tool, limit, config.ServerPath(e.call.ConfigDir, name),
	)
}

func (e *toolTimeoutError) Unwrap() error { return context.DeadlineExceeded }
