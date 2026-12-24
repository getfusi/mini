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

// WithinStartTimeout bounds startup and waiting for another start by handshake_timeout,
// falling back to tool_timeout when handshake_timeout is "0". Both "0" means no limit.
func WithinStartTimeout(ctx context.Context, c ToolCall, start func(context.Context) error) error {
	limit, bounded := handshakeTimeout(c.Server.HandshakeTimeout)
	explain := startExceededHandshakeTimeout
	if !bounded {
		limit, bounded = c.Server.ToolCallLimit()
		explain = startExceededToolTimeout
	}
	if !bounded {
		return start(ctx)
	}
	startCtx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	err := start(startCtx)
	if err != nil && ctx.Err() == nil && startCtx.Err() != nil {
		return explain(c, limit, err)
	}
	return err
}

func startExceededHandshakeTimeout(c ToolCall, limit time.Duration, err error) error {
	p := DialParams{Server: c.Server, ConfigDir: c.ConfigDir}
	return fmt.Errorf("connect to %s: %w", c.Server.Name, handshakeTimeoutError(limit, p, err))
}

func startExceededToolTimeout(c ToolCall, limit time.Duration, _ error) error {
	return &PlainError{
		Msg: fmt.Sprintf(
			"%s didn't start within tool_timeout (%s); raise tool_timeout in %s",
			c.Server.Name,
			cmp.Or(c.Server.ToolTimeout, limit.String()),
			config.ServerPath(c.ConfigDir, c.Server.Name),
		),
		Err: context.DeadlineExceeded,
	}
}

type toolTimeoutError struct {
	call  ToolCall
	limit time.Duration
}

func (e *toolTimeoutError) Error() string {
	name := e.call.Server.Name
	limit := cmp.Or(e.call.Server.ToolTimeout, e.limit.String())
	return fmt.Sprintf(
		"%s's %s didn't finish within tool_timeout (%s); raise tool_timeout in %s to allow longer; the tool may still finish, so check before you repeat it",
		name,
		e.call.Tool,
		limit,
		config.ServerPath(e.call.ConfigDir, name),
	)
}

func (e *toolTimeoutError) Unwrap() error { return context.DeadlineExceeded }
