package server

import (
	"fmt"
	"slices"
	"strings"
	"sync"
)

type upstreamSet struct {
	mu     sync.RWMutex
	byName map[string]*upstreamServer
	closed bool
}

func newUpstreamSet() *upstreamSet {
	return &upstreamSet{byName: make(map[string]*upstreamServer)}
}

func (s *upstreamSet) get(name string) *upstreamServer {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.byName[nameKey(name)]
}

func (s *upstreamSet) snapshot() []*upstreamServer {
	s.mu.RLock()
	defer s.mu.RUnlock()
	upstreams := make([]*upstreamServer, 0, len(s.byName))
	for _, u := range s.byName {
		upstreams = append(upstreams, u)
	}
	return upstreams
}

func (s *upstreamSet) configNames() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	names := make([]string, 0, len(s.byName))
	for _, u := range s.byName {
		if u.fromConfig {
			names = append(names, u.cfg.Name)
		}
	}
	slices.Sort(names)
	return names
}

// Once the set is closed, swap installs nothing and reports false; a remove still succeeds.
func (s *upstreamSet) swap(name string, next *upstreamServer) (prev *upstreamServer, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed && next != nil {
		return nil, false
	}
	prev = s.byName[nameKey(name)]
	if next == nil {
		delete(s.byName, nameKey(name))
	} else {
		s.byName[nameKey(name)] = next
	}
	return prev, true
}

func (s *upstreamSet) close() []*upstreamServer {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	upstreams := make([]*upstreamServer, 0, len(s.byName))
	for _, u := range s.byName {
		upstreams = append(upstreams, u)
	}
	clear(s.byName)
	return upstreams
}

// A broadcast waiter takes the channel before reading the state it guards, so it never misses a change after its read.
type broadcast struct {
	mu sync.Mutex
	ch chan struct{}
}

func newBroadcast() *broadcast {
	return &broadcast{ch: make(chan struct{})}
}

func (b *broadcast) wait() <-chan struct{} {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.ch
}

func (b *broadcast) signal() {
	b.mu.Lock()
	defer b.mu.Unlock()
	close(b.ch)
	b.ch = make(chan struct{})
}

type nameLocks struct {
	mu    sync.Mutex
	locks map[string]*nameLock
}
type nameLock struct {
	sync.Mutex
	refs int
}

func (l *nameLocks) lock(name string) (unlock func()) {
	name = nameKey(name)
	l.mu.Lock()
	nl := l.entryLocked(name)
	nl.refs++
	l.mu.Unlock()
	nl.Lock()
	return func() { l.release(name, nl) }
}

func (l *nameLocks) tryLock(name string) (unlock func(), ok bool) {
	name = nameKey(name)
	l.mu.Lock()
	defer l.mu.Unlock()
	nl := l.entryLocked(name)
	// A held lock has refs > 0, so failing here leaves no entry behind.
	if !nl.TryLock() {
		return nil, false
	}
	nl.refs++
	return func() { l.release(name, nl) }, true
}

func (l *nameLocks) entryLocked(name string) *nameLock {
	if l.locks == nil {
		l.locks = make(map[string]*nameLock)
	}
	nl := l.locks[name]
	if nl == nil {
		nl = &nameLock{}
		l.locks[name] = nl
	}
	return nl
}

func (l *nameLocks) release(name string, nl *nameLock) {
	nl.Unlock()
	l.mu.Lock()
	defer l.mu.Unlock()
	if nl.refs--; nl.refs == 0 {
		delete(l.locks, name)
	}
}

func nameKey(name string) string { return strings.ToLower(name) }

func (s *Server) isKnownServer(name string) bool {
	return s.upstreams.get(name) != nil
}

func (s *Server) isConfigServer(name string) bool {
	u := s.upstreams.get(name)
	return u != nil && u.fromConfig
}

func (s *Server) isUpstreamConnected(name string) bool {
	u := s.upstreams.get(name)
	return u != nil && u.currentConn() != nil
}

func (s *Server) getUpstream(serverName string) (*upstreamServer, error) {
	u := s.upstreams.get(serverName)
	if u == nil {
		return nil, fmt.Errorf("server not connected: %s", serverName)
	}
	return u, nil
}

func (s *Server) snapshotUpstreams() []*upstreamServer {
	return s.upstreams.snapshot()
}

func (s *Server) snapshotConnectedUpstreams() []*upstreamServer {
	upstreams := s.upstreams.snapshot()
	return slices.DeleteFunc(upstreams, func(u *upstreamServer) bool { return u.currentConn() == nil })
}
