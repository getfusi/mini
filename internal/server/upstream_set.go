package server

import (
	"slices"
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
