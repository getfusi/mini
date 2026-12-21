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
