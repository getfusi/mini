package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/invoke"
	"github.com/getfusi/mini/internal/transport"
)

// upstreamServer is one incarnation of a server: from the start of its first connect until it is
// stopped. A config edit or a login replaces it with a new incarnation.
type upstreamServer struct {
	cfg           config.ServerConfig
	saved         config.ServerConfig
	open          openFunc // a field so a test can hand an incarnation a connection without dialing
	holdStartedAt time.Time
	ctx           context.Context
	cancel        context.CancelFunc
	clock         clock.Clock
	group         goroutineGroup

	mu                 sync.RWMutex
	conn               transport.Connection
	toolDefs           []transport.ToolDefinition
	appliedPermissions *config.PermissionsConfig
	ready              bool
	openLoopRunning    bool
	failure            startupFailure
	lastConnectErr     error
	loginSavedAt       time.Time
	// merged into every later load, so the next check must compare with it to not see an edit of the file
	detectedAuth *config.AuthConfig

	refresher toolListRefresher

	calls          atomic.Int64
	errs           atomic.Int64
	totalLatencyMs atomic.Int64
	estTokensSaved atomic.Int64
	lastCallAt     atomic.Pointer[time.Time]
	lastErrMsg     atomic.Pointer[string]
}

type openFunc func(context.Context, config.ServerConfig) (transport.Connection, transport.ToolList, error)

func (s *Server) newUpstreamServer(sc config.ServerConfig) *upstreamServer {
	ctx, cancel := context.WithCancel(context.Background())
	perm := sc.Permissions
	sc.Permissions = nil // appliedPermissions is the only copy, since an edit changes it in place
	u := &upstreamServer{
		cfg: sc, saved: withOwnAuth(sc), appliedPermissions: perm,
		holdStartedAt: s.clock.Now(), ctx: ctx, cancel: cancel, clock: s.clock,
		open: s.openUpstream,
	}
	u.refresher.startWorker = func() bool { return u.group.Go(func() { s.runToolRefreshes(u.ctx, u) }) }
	return u
}

// The record outlives its config, whose Auth goes on to connect and log in; a write through it would look like an edit.
func withOwnAuth(sc config.ServerConfig) config.ServerConfig {
	sc.Auth = sc.Auth.Clone()
	return sc
}

func (u *upstreamServer) callTool(
	ctx context.Context,
	conn transport.Connection,
	call transport.ToolCallParams,
) (json.RawMessage, error) {
	params, err := json.Marshal(call)
	if err != nil {
		return nil, fmt.Errorf("marshal params: %w", err)
	}
	start := u.clock.Now()
	u.calls.Add(1)
	u.lastCallAt.Store(&start)
	raw, err := conn.Call(ctx, "tools/call", params)
	u.totalLatencyMs.Add(u.clock.Since(start).Milliseconds())
	if err != nil {
		u.recordError(err)
		return nil, err
	}
	toolErr := invoke.CheckResult(raw)
	if toolErr != nil && !errors.Is(toolErr, invoke.ErrInputRequired) {
		u.recordError(toolErr)
	}
	return raw, toolErr
}

func (u *upstreamServer) currentConn() transport.Connection {
	u.mu.RLock()
	defer u.mu.RUnlock()
	return u.conn
}

// Never returns err's own text: every agent reads the status, and err can quote what the server sent one of them.
func (u *upstreamServer) statusErrorText(err error) string {
	var httpStatus *transport.HTTPStatusError
	var unauthorized *transport.UnauthorizedError
	switch {
	case errors.Is(err, transport.ErrReauthRequired):
		return fmt.Sprintf("%s needs a login; run `mini login %s`", u.cfg.Name, u.cfg.Name)
	case errors.As(err, &unauthorized):
		return "the server answered with HTTP status 401"
	case errors.As(err, &httpStatus):
		return fmt.Sprintf("the server answered with HTTP status %d", httpStatus.StatusCode)
	case errors.Is(err, context.DeadlineExceeded):
		return "the call timed out"
	case errors.Is(err, context.Canceled):
		return "the call was cancelled"
	case transport.IsConnectionError(err) && errors.Is(err, syscall.ECONNREFUSED):
		return "the server refused the connection"
	case transport.IsConnectionError(err):
		return "the connection to the server closed or failed"
	}
	return "the call failed; only the agent that made it got the error text"
}

func (u *upstreamServer) recordError(err error) {
	u.errs.Add(1)
	msg := u.statusErrorText(err)
	u.lastErrMsg.Store(&msg)
}

func (u *upstreamServer) stats() map[string]any {
	st := map[string]any{
		"calls":  u.calls.Load(),
		"errors": u.errs.Load(),
	}
	u.appendLastCall(st)
	u.appendLastError(st)
	u.appendStatus(st)
	u.appendPerfStats(st)
	return st
}

func (u *upstreamServer) appendLastCall(st map[string]any) {
	if t := u.lastCallAt.Load(); t != nil {
		st["last_call"] = t.Format(time.RFC3339)
	}
}

func (u *upstreamServer) appendLastError(st map[string]any) {
	if msg := u.lastErrMsg.Load(); msg != nil && *msg != "" {
		st["last_error"] = *msg
	}
}

func (u *upstreamServer) appendStatus(st map[string]any) {
	if u.isOpenLoopRunning() {
		st["status"] = "reconnecting"
		return
	}
	st["status"] = "connected"
}

func (u *upstreamServer) appendPerfStats(st map[string]any) {
	if c := u.calls.Load(); c > 0 {
		totalMs := u.totalLatencyMs.Load()
		st["total_latency_ms"] = totalMs
		st["avg_latency_ms"] = totalMs / c
	}
	if saved := u.estTokensSaved.Load(); saved > 0 {
		st["est_tokens_saved"] = saved
	}
}

func (u *upstreamServer) recordTokensSaved(session *Session, latencyMs, saved int64) {
	if saved > 0 {
		u.estTokensSaved.Add(saved)
	}
	session.recordCall(latencyMs, saved, false)
}
