package server

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/transport"
)

type Session struct {
	mu           sync.RWMutex
	projections  map[string]*config.ProjectionConfig
	conns        map[string]transport.Connection
	lastUsed     time.Time
	activeCalls  int
	clock        clock.Clock
	toolsChanged toolsChangedOutbox
	dialMu       sync.Mutex
	dialMap      map[string]*dialOnce
	inFlightMu   sync.Mutex
	inFlight     map[string]context.CancelFunc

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

type dialOnce struct {
	mu   sync.Mutex
	conn transport.Connection
	err  error
	done bool
}

func (s *Session) dialOnceFor(
	serverName string,
	dial func() (transport.Connection, error),
) (transport.Connection, error) {
	d := s.getDialOnce(serverName)
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.done {
		return d.conn, d.err
	}
	d.conn, d.err = dial()
	if d.err == nil {
		d.done = true
	}
	return d.conn, d.err
}

func (s *Session) getDialOnce(serverName string) *dialOnce {
	s.dialMu.Lock()
	defer s.dialMu.Unlock()
	if d := s.dialMap[serverName]; d != nil {
		return d
	}
	d := &dialOnce{}
	s.dialMap[serverName] = d
	return d
}

func newSession(clock clock.Clock) *Session {
	return &Session{
		projections:  make(map[string]*config.ProjectionConfig),
		conns:        make(map[string]transport.Connection),
		dialMap:      make(map[string]*dialOnce),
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

func (s *Session) markInitialized() {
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

func (s *Session) Conn(serverName string) transport.Connection {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.conns[serverName]
}

// GetOrSetConn keeps the first connection stored for serverName, closing conn if it lost a concurrent dial.
func (s *Session) GetOrSetConn(serverName string, conn transport.Connection) transport.Connection {
	s.mu.Lock()
	defer s.mu.Unlock()
	if existing := s.conns[serverName]; existing != nil {
		conn.Close() //nolint:errcheck // The existing connection wins; Close only releases the redundant dial result.
		return existing
	}
	s.conns[serverName] = conn
	return conn
}

func (s *Session) RemoveConn(serverName string) {
	s.mu.Lock()
	conn := s.conns[serverName]
	delete(s.conns, serverName)
	s.mu.Unlock()
	if conn != nil {
		conn.Close() //nolint:errcheck // The connection is removed; Close only releases the removed session resource.
	}
	// or the next call would reuse the broken connection its dialOnce still holds
	s.dialMu.Lock()
	delete(s.dialMap, serverName)
	s.dialMu.Unlock()
}

// EvictConn removes conn only while it is serverName's and leaves closing it to its owner, so a racing
// caller can't close a connection another goroutine is still using.
func (s *Session) EvictConn(serverName string, conn transport.Connection) {
	s.mu.Lock()
	if s.conns[serverName] == conn {
		delete(s.conns, serverName)
	}
	s.mu.Unlock()
	s.dialMu.Lock()
	delete(s.dialMap, serverName)
	s.dialMu.Unlock()
}

func (s *Session) Close() {
	s.cancelListens()
	s.mu.Lock()
	for _, conn := range s.conns {
		conn.Close() //nolint:errcheck // Session shutdown has no caller to receive connection cleanup errors.
	}
	s.conns = make(map[string]transport.Connection)
	s.mu.Unlock()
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
