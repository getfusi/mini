//go:build test

package server

import (
	"time"

	"github.com/getfusi/mini/internal/config"
)

// recordConfigServers doesn't connect; a server not running yet gets an incarnation whose startup hold has passed.
func (s *Server) recordConfigServers(servers []config.ServerConfig) {
	for _, sc := range servers {
		if !sc.IsEnabled() {
			continue
		}
		if u := s.upstreams.get(sc.Name); u != nil {
			u.fromConfig, u.saved = true, withOwnAuth(sc)
			continue
		}
		u := s.startupInstall(sc)
		u.holdStartedAt = time.Time{}
		s.upstreams.swap(sc.Name, u)
	}
	s.startupChanged.signal()
}

func (s *Server) openConnectWindow(name string) {
	sc := config.ServerConfig{Name: name}
	if u := s.upstreams.get(name); u != nil {
		sc = u.cfg
	}
	s.upstreams.swap(
		name,
		s.newUpstreamServer(sc, upstreamOrigin{fromConfig: true}),
	)
	s.startupChanged.signal()
}

func (s *Server) startupInstall(sc config.ServerConfig) *upstreamServer {
	if u := s.upstreams.get(sc.Name); u != nil {
		return u
	}
	return s.newUpstreamServer(sc, upstreamOrigin{fromConfig: true})
}

func (s *Server) liveProjections(name string) map[string]*config.ProjectionConfig {
	s.stateMu.RLock()
	defer s.stateMu.RUnlock()
	return s.projections[name]
}

func (s *Server) hasAuthFlow(name string) bool {
	s.logins.mu.Lock()
	defer s.logins.mu.Unlock()
	return s.logins.byName[name] != nil
}

func (s *Server) waitForUpstreamGoroutines() {
	for _, u := range s.upstreams.snapshot() {
		u.group.Wait()
	}
}
