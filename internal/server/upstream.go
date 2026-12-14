package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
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
	fromConfig    bool
	saved         config.ServerConfig
	holdStartedAt time.Time
	ctx           context.Context
	cancel        context.CancelFunc
	clock         clock.Clock
	group         goroutineGroup

	mu                 sync.RWMutex
	conn               transport.Connection
	lastDefs           []transport.ToolDefinition
	appliedPermissions *config.PermissionsConfig
	ready              bool
	openLoopRunning    bool
	failure            startupFailure
	lastConnectErr     error
	loginSavedAt       time.Time
	// merged into every later load, so the next check must compare with it to not see an edit of the file
	detectedAuth *config.AuthConfig

	sem         chan struct{}
	onReconnect func()
	refresher   toolListRefresher

	calls          atomic.Int64
	errs           atomic.Int64
	totalLatencyMs atomic.Int64
	estTokensSaved atomic.Int64
	lastCallAt     atomic.Pointer[time.Time]
	lastErrMsg     atomic.Pointer[string]
}

type upstreamOrigin struct {
	fromConfig bool
}

func (s *Server) newUpstreamServer(sc config.ServerConfig, origin upstreamOrigin) *upstreamServer {
	ctx, cancel := context.WithCancel(context.Background())
	perm := sc.Permissions
	sc.Permissions = nil // appliedPermissions is the only copy, since an edit changes it in place
	u := &upstreamServer{
		cfg: sc, fromConfig: origin.fromConfig, saved: withOwnAuth(sc), appliedPermissions: perm,
		holdStartedAt: s.clock.Now(), ctx: ctx, cancel: cancel, clock: s.clock,
	}
	u.refresher.startWorker = func() bool { return u.group.Go(func() { s.runToolRefreshes(u.ctx, u) }) }
	if sc.MaxPendingRequests > 0 {
		u.sem = make(chan struct{}, sc.MaxPendingRequests)
	}
	return u
}

// The record outlives its config, whose Auth goes on to connect and log in; a write through it would look like an edit.
func withOwnAuth(sc config.ServerConfig) config.ServerConfig {
	sc.Auth = sc.Auth.Clone()
	return sc
}

func (s *Server) newConfigServer(sc config.ServerConfig) *upstreamServer {
	return s.newUpstreamServer(sc, upstreamOrigin{fromConfig: true})
}

type callToolParams struct {
	Tool string
	Args map[string]any
	MRTR *transport.ToolCallMRTR
}

func (u *upstreamServer) callTool(ctx context.Context, p callToolParams) (json.RawMessage, error) {
	if err := u.acquireSem(); err != nil {
		return nil, err
	}
	if u.sem != nil {
		defer func() { <-u.sem }()
	}
	params, err := json.Marshal(transport.NewToolCallParams(p.Tool, p.Args, p.MRTR))
	if err != nil {
		return nil, fmt.Errorf("marshal params: %w", err)
	}
	return u.dispatchCall(ctx, params)
}

func (u *upstreamServer) acquireSem() error {
	if u.sem == nil {
		return nil
	}
	select {
	case u.sem <- struct{}{}:
		return nil
	default:
		slog.Warn("upstream request queue full", "server", u.cfg.Name, "limit", cap(u.sem))
		return fmt.Errorf("upstream %s: request queue full (limit %d)", u.cfg.Name, cap(u.sem))
	}
}

func (u *upstreamServer) dispatchCall(ctx context.Context, params json.RawMessage) (json.RawMessage, error) {
	now := u.clock.Now()
	u.calls.Add(1)
	u.lastCallAt.Store(&now)
	conn := u.currentConn()
	if conn == nil {
		return nil, fmt.Errorf("server %q is still connecting; try again in a few seconds", u.cfg.Name)
	}
	raw, err := callConn(ctx, conn, params)
	if err != nil {
		return nil, u.recordCallError(err)
	}
	toolErr := invoke.CheckResult(raw)
	if toolErr != nil && !errors.Is(toolErr, invoke.ErrInputRequired) {
		u.recordError(toolErr.Error())
	}
	return raw, toolErr
}

func callConn(ctx context.Context, conn transport.Connection, params json.RawMessage) (json.RawMessage, error) {
	// Not under u.mu, so a reconnect needn't wait for in-flight calls. Closing mid-call is safe: HTTP Close stops
	// only the notification listener, and stdio Close kills the subprocess, which fails the call.
	return conn.Call(ctx, "tools/call", params)
}

func (u *upstreamServer) currentConn() transport.Connection {
	u.mu.RLock()
	defer u.mu.RUnlock()
	return u.conn
}

func (u *upstreamServer) recordCallError(err error) error {
	u.recordError(transport.RedactedError(err).Error())
	return classifyCallError(err)
}

const maxErrMsgBytes = 512

func (u *upstreamServer) recordError(msg string) {
	u.errs.Add(1)
	if len(msg) > maxErrMsgBytes {
		msg = msg[:maxErrMsgBytes] + "…"
	}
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
	u.appendPending(st)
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

func (u *upstreamServer) appendPending(st map[string]any) {
	if u.sem == nil {
		return
	}
	st["pending"] = len(u.sem)
	st["pending_limit"] = cap(u.sem)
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

func (u *upstreamServer) recordSaved(session *Session, latencyMs, saved int64) {
	if saved > 0 {
		u.estTokensSaved.Add(saved)
	}
	session.recordCall(latencyMs, saved, false)
}

// classifyCallError spares calls cut short and JSON-RPC errors: only the connection's faults call for a reconnect.
func classifyCallError(err error) error {
	var rpcErr *transport.RPCError
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) || errors.As(err, &rpcErr) {
		return err
	}
	return connError{err}
}

// markConnError skips classifying: a transport error that timed out still means the connection is gone.
func markConnError(err error) error { return connError{err} }

type connError struct{ err error }

func (e connError) Error() string { return e.err.Error() }
func (e connError) Unwrap() error { return e.err }
func isConnError(err error) bool {
	var ce connError
	return errors.As(err, &ce)
}
