//go:build test

package invoke_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/invoke"
	"github.com/getfusi/mini/internal/transport"
)

func callDeadline(t *testing.T, toolTimeout string) (time.Duration, bool) {
	t.Helper()
	var left time.Duration
	var bounded bool
	call := invoke.ToolCall{Server: config.ServerConfig{Name: "svc", ToolTimeout: toolTimeout}, Tool: "op"}
	_, err := invoke.WithinToolTimeout(t.Context(), call, func(ctx context.Context) (json.RawMessage, error) {
		var deadline time.Time
		deadline, bounded = ctx.Deadline()
		left = time.Until(deadline)
		return nil, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return left, bounded
}

func TestWithinToolTimeout_unsetGivesACall55s(t *testing.T) {
	left, bounded := callDeadline(t, "")
	if !bounded || left > 55*time.Second || left < 50*time.Second {
		t.Fatalf("call deadline in %v (bounded %v), want 55s", left, bounded)
	}
}

func TestWithinToolTimeout_configuredValueApplies(t *testing.T) {
	left, bounded := callDeadline(t, "5m")
	if !bounded || left > 5*time.Minute || left < 5*time.Minute-5*time.Second {
		t.Fatalf("call deadline in %v (bounded %v), want 5m", left, bounded)
	}
}

func TestWithinToolTimeout_zeroSetsNoDeadline(t *testing.T) {
	if left, bounded := callDeadline(t, "0"); bounded {
		t.Fatalf("call deadline in %v with tool_timeout 0, want none", left)
	}
}

type unansweredConn struct{ transport.FakeConnection }

func (*unansweredConn) Call(ctx context.Context, _ string, _ json.RawMessage) (json.RawMessage, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestInvokeRaw_namesToolTimeoutWhenTheCallRunsOut(t *testing.T) {
	_, err := invoke.InvokeRaw(t.Context(), invoke.InvokeRawParams{
		Conn:      &unansweredConn{},
		Server:    config.ServerConfig{Name: "svc", ToolTimeout: "0.05s"},
		ConfigDir: "/cfg",
		Tool:      "op",
	})
	want := "svc's op didn't finish within tool_timeout (0.05s); raise tool_timeout in /cfg/servers/svc.yaml to allow longer; the tool may still finish, so check before you repeat it"
	if err == nil || err.Error() != want || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("InvokeRaw error = %v, want %q", err, want)
	}
}

func TestInvokeRaw_callerCancellingIsNotATimeout(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := invoke.InvokeRaw(ctx, invoke.InvokeRawParams{
		Conn: &unansweredConn{}, Server: config.ServerConfig{Name: "svc", ToolTimeout: "1m"}, Tool: "op",
	})
	if !errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("InvokeRaw error = %v, want the caller's cancellation", err)
	}
}

func TestInvokeRaw_callerDeadlineIsNotATimeoutOfTheTool(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	_, err := invoke.InvokeRaw(ctx, invoke.InvokeRawParams{
		Conn: &unansweredConn{}, Server: config.ServerConfig{Name: "svc", ToolTimeout: "1m"}, Tool: "op",
	})
	if !errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "tool_timeout") {
		t.Fatalf("InvokeRaw error = %v, want the caller's deadline, not a tool_timeout of 1m", err)
	}
}

func TestWithinStartTimeout_aStartThatNeverEndsFailsNamingTheSettingThatLimitedIt(t *testing.T) {
	for name, tc := range map[string]struct {
		server config.ServerConfig
		after  time.Duration
		want   string
	}{
		"handshake_timeout": {
			server: config.ServerConfig{HandshakeTimeout: "3s", ToolTimeout: "1s"}, after: 3 * time.Second,
			want: "connect to svc: it didn't start within handshake_timeout (3s). Run its command in a terminal to see why, " +
				"or raise handshake_timeout in /cfg/servers/svc.yaml",
		},
		"tool_timeout when handshake_timeout is off": {
			server: config.ServerConfig{HandshakeTimeout: "0", ToolTimeout: "7s"}, after: 7 * time.Second,
			want: "svc didn't start within tool_timeout (7s); raise tool_timeout in /cfg/servers/svc.yaml",
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				tc.server.Name, tc.server.Command = "svc", "svc-mcp"
				began := time.Now()
				err := invoke.WithinStartTimeout(t.Context(), invoke.ToolCall{Server: tc.server, ConfigDir: "/cfg"},
					func(ctx context.Context) error {
						<-ctx.Done()
						return ctx.Err()
					})
				if err == nil || err.Error() != tc.want || !errors.Is(err, context.DeadlineExceeded) {
					t.Errorf("error = %v, want the timeout %q", err, tc.want)
				}
				if waited := time.Since(began); waited != tc.after {
					t.Errorf("gave up after %v, want %v", waited, tc.after)
				}
			})
		})
	}
}
