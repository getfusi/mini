//go:build test

package server

import (
	"testing"

	"github.com/getfusi/mini/internal/config"
)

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

func TestUpstreamSet_getFindsAServerWhateverTheCaseOfItsName(t *testing.T) {
	set := newUpstreamSet()
	u := &upstreamServer{cfg: config.ServerConfig{Name: "GitHub"}}
	set.swap("GitHub", u)

	if set.get("github") != u {
		t.Error(`get("github") did not find the server installed as "GitHub"`)
	}
	if prev, _ := set.swap("GITHUB", nil); prev != u {
		t.Error(`removing "GITHUB" did not remove the server installed as "GitHub"`)
	}
}
