package server

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/transport"
)

type Session struct {
	mu            sync.RWMutex
	projections   map[string]*config.ProjectionConfig
	conns         map[*upstreamServer]transport.Connection
	lastUsed      time.Time
	activeCalls   int
	serverFolder  serverFolder
	folderWarning sync.Once
	clock         clock.Clock
	toolsChanged  toolsChangedOutbox
	dialLocksMu   sync.Mutex
	dialLocks     map[*upstreamServer]chan struct{}
	inFlightMu    sync.Mutex
	inFlight      map[string]context.CancelFunc

	initDone      chan struct{}
	initAbort     chan struct{}
	initOnce      sync.Once
	initAbortOnce sync.Once

	clientReady atomic.Bool
	// HTTP sessions keep the initialization gate even for modern requests: the stdio proxy runs the
	// handshake for its modern agents and learns from "not initialized" that the daemon lost it.
	httpSession    atomic.Bool
	modern         atomic.Bool
	listensMu      sync.Mutex
	listens        map[string]context.CancelFunc
	listenTools    map[string]bool
	totalCalls     atomic.Int64
	totalErrors    atomic.Int64
	totalLatencyMs atomic.Int64
	estTokensSaved atomic.Int64
}

func newSession(clock clock.Clock) *Session {
	return &Session{
		projections:  make(map[string]*config.ProjectionConfig),
		conns:        make(map[*upstreamServer]transport.Connection),
		dialLocks:    make(map[*upstreamServer]chan struct{}),
		inFlight:     make(map[string]context.CancelFunc),
		listens:      make(map[string]context.CancelFunc),
		listenTools:  make(map[string]bool),
		lastUsed:     clock.Now(),
		clock:        clock,
		initDone:     make(chan struct{}),
		initAbort:    make(chan struct{}),
		toolsChanged: newToolsChangedOutbox(),
	}
}

func (s *Session) setServerFolder(header string) {
	if folder := serverFolderFromHeader(header); folder != "" {
		s.rememberServerFolder(serverFolderAt(folder))
	}
}

func serverFolderFromHeader(header string) string {
	path, err := url.PathUnescape(header)
	if err != nil || !filepath.IsAbs(path) {
		return ""
	}
	return path
}

func (s *Session) rememberServerFolder(folder serverFolder) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if folder.identity == nil && s.serverFolder.identity != nil {
		// Its servers may still run, and finding them takes the identity it had.
		s.serverFolder.deleted = true
		return
	}
	s.serverFolder = folder
}

func (s *Session) lastServerFolder() serverFolder {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.serverFolder
}

func (s *Session) allowedServerFolder() serverFolder {
	folder := s.lastServerFolder()
	// macOS keeps apps out of Documents and Desktop until the user allows them, and Node exits when started there.
	if folder.path == "" || !isForbidden(folder.path) {
		return folder
	}
	s.folderWarning.Do(func() {
		slog.Warn("mini isn't allowed to open the chat's folder, so its servers start in mini's own")
	})
	return serverFolder{}
}

func isForbidden(folder string) bool {
	dir, err := os.Open(folder)
	if err == nil {
		err = dir.Close()
	}
	return errors.Is(err, fs.ErrPermission)
}

func (s *Session) markInitialized() {
	// This is a Once because requests arrive at the same time: the first marks the session ready and the
	// rest wait here until it has. Without that wait, a later request can be told "not initialized".
	s.initOnce.Do(func() {
		close(s.initDone)
		slog.Debug("session initialized")
	})
}

func (s *Session) markClientReady() {
	select {
	case <-s.initDone:
		s.clientReady.Store(true)
	default:
	}
}

func (s *Session) markAborted() {
	s.initAbortOnce.Do(func() { close(s.initAbort) })
	s.cancelListens()
}

func (s *Session) waitInitialized(ctx context.Context) bool {
	select {
	case <-s.initDone:
		return true
	default:
	}
	select {
	case <-s.initDone:
		return true
	case <-s.initAbort:
		return false
	case <-ctx.Done():
		return false
	}
}

func (s *Session) SetProjection(toolFullName string, p *config.ProjectionConfig) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.projections[toolFullName] = p
	s.lastUsed = s.clock.Now()
}

func (s *Session) Projection(toolFullName string) *config.ProjectionConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.projections[toolFullName]
}

func (s *Session) projectionTrials(server string) map[string]*config.ProjectionConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	rules := make(map[string]*config.ProjectionConfig)
	for fullName, rule := range s.projections {
		if tool, ok := strings.CutPrefix(fullName, toolFullName(server, "")); ok && rule != nil {
			rules[tool] = rule
		}
	}
	return rules
}

func (s *Session) Conn(upstream *upstreamServer) transport.Connection {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.conns[upstream]
}

func (s *Session) SetConn(upstream *upstreamServer, conn transport.Connection) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.conns[upstream] = conn
}

func (s *Session) CloseRetiredConn(upstream *upstreamServer) {
	s.mu.Lock()
	conn := s.conns[upstream]
	delete(s.conns, upstream)
	s.mu.Unlock()
	s.deleteDialLock(upstream)
	if conn != nil {
		conn.Close() //nolint:errcheck // The server is retired; nobody is left to act on the error.
	}
}

// ForgetAndCloseConn leaves a newer stored connection in place, since a call can fail after another call has redialed.
func (s *Session) ForgetAndCloseConn(upstream *upstreamServer, conn transport.Connection) {
	s.mu.Lock()
	if s.conns[upstream] == conn {
		delete(s.conns, upstream)
	}
	s.mu.Unlock()
	conn.Close() //nolint:errcheck // The caller returns its own error.
}

func (s *Session) lockDial(ctx context.Context, upstream *upstreamServer) (unlock func(), err error) {
	s.dialLocksMu.Lock()
	lock := s.dialLocks[upstream]
	if lock == nil {
		lock = make(chan struct{}, 1)
		s.dialLocks[upstream] = lock
	}
	s.dialLocksMu.Unlock()
	select {
	case lock <- struct{}{}:
		return func() { <-lock }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *Session) deleteDialLock(upstream *upstreamServer) {
	s.dialLocksMu.Lock()
	delete(s.dialLocks, upstream)
	s.dialLocksMu.Unlock()
}

func (s *Session) Close() {
	s.cancelListens()
	s.mu.Lock()
	conns := s.conns
	s.conns = make(map[*upstreamServer]transport.Connection)
	s.mu.Unlock()
	inParallel(maps.Values(conns), func(conn transport.Connection) {
		conn.Close() //nolint:errcheck // Session shutdown has no caller to receive connection cleanup errors.
	})
	s.closeToolsChangedStreams()
	slog.Debug("session closed")
}

func (s *Session) touch() {
	s.mu.Lock()
	s.lastUsed = s.clock.Now()
	s.mu.Unlock()
}

func (s *Session) beginCall() {
	s.mu.Lock()
	s.activeCalls++
	s.lastUsed = s.clock.Now()
	s.mu.Unlock()
}

func (s *Session) endCall() {
	s.mu.Lock()
	s.activeCalls--
	s.lastUsed = s.clock.Now()
	s.mu.Unlock()
}

func (s *Session) recordCall(latencyMs, tokensSaved int64, isErr bool) {
	s.totalCalls.Add(1)
	s.totalLatencyMs.Add(latencyMs)
	s.estTokensSaved.Add(tokensSaved)
	if isErr {
		s.totalErrors.Add(1)
	}
}

func (s *Session) idleDuration(deadline time.Time) (time.Duration, bool) {
	if s.toolsChanged.hasOpenStream() {
		return 0, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.activeCalls != 0 {
		return 0, false
	}
	if !s.lastUsed.Before(deadline) {
		return 0, false
	}
	return s.clock.Since(s.lastUsed), true
}
