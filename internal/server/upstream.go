package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	saved         config.ServerConfig
	open          openFunc // a field so a test can hand an incarnation a connection without dialing
	holdStartedAt time.Time
	ctx           context.Context
	cancel        context.CancelFunc
	clock         clock.Clock
	group         goroutineGroup

	mu                 sync.RWMutex
	conn               transport.Connection
	mainFolder         serverFolder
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

type openFunc func(ctx context.Context, sc config.ServerConfig, dir string) (
	transport.Connection, transport.ToolList, error,
)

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
		u.recordCallError(err)
		return nil, err
	}
	toolErr := invoke.CheckResult(raw)
	if toolErr != nil && !errors.Is(toolErr, invoke.ErrInputRequired) {
		u.recordError(toolErr.Error())
	}
	return raw, toolErr
}

func (u *upstreamServer) openMainProcess(
	ctx context.Context,
	sc config.ServerConfig,
) (transport.Connection, transport.ToolList, error) {
	folder := folderForMainProcess(sc)
	u.mu.Lock()
	u.mainFolder = folder
	u.mu.Unlock()
	return u.open(ctx, sc, folder.path)
}

func (u *upstreamServer) mainProcessFolder() serverFolder {
	u.mu.RLock()
	defer u.mu.RUnlock()
	return u.mainFolder
}

func (u *upstreamServer) isMainProcessConnected() bool {
	u.mu.RLock()
	defer u.mu.RUnlock()
	return u.conn != nil && u.ready && !u.openLoopRunning
}

func (u *upstreamServer) currentConn() transport.Connection {
	u.mu.RLock()
	defer u.mu.RUnlock()
	return u.conn
}

func (u *upstreamServer) recordCallError(err error) {
	u.recordError(u.explainToAgent(err))
}

// explainToAgent sends an agent to the login action, not to mini login, whose browser opens without its checks.
func (u *upstreamServer) explainToAgent(err error) string {
	failure, _ := terminalStartupFailure(err)
	if status, needsLogin := failure.(needsLoginStatus); needsLogin && u.cfg.AgentAdded {
		return status.reason(u.cfg.Name)
	}
	return transport.RedactedError(err).Error()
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
