//go:build test

package server

import (
	"context"
	"testing"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/transport"
)

func (s *Server) startWith(sc config.ServerConfig, open openFunc) *upstreamServer {
	u := s.newUpstreamServer(sc)
	u.open = open
	unlock := s.serverLocks.lock(sc.Name)
	s.replace(sc.Name, u)
	unlock()
	return u
}

func (s *Server) startConnecting(sc config.ServerConfig) *upstreamServer {
	return s.startWith(
		sc,
		func(ctx context.Context, _ config.ServerConfig) (transport.Connection, transport.ToolList, error) {
			<-ctx.Done()
			return nil, transport.ToolList{}, ctx.Err()
		},
	)
}

// startFailing returns once the open loop has stopped, so err must be a failure a retry can't fix.
func (s *Server) startFailing(sc config.ServerConfig, err error) *upstreamServer {
	u := s.startWith(sc, func(context.Context, config.ServerConfig) (transport.Connection, transport.ToolList, error) {
		return nil, transport.ToolList{}, err
	})
	s.WaitForStartupConnects()
	return u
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
