package server

import (
	"log/slog"
	"slices"
	"sync"

	"github.com/getfusi/mini/internal/auth/provider"
	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/configui"
	"github.com/getfusi/mini/internal/projection"
	"github.com/getfusi/mini/internal/registry"
	"github.com/getfusi/mini/internal/response"
)

type Server struct {
	cfg              *config.Config
	configDir        string
	settingsErr      error
	reg              *registry.Registry
	upstreams        *upstreamSet
	startupChanged   *broadcast
	stopWaiting      chan struct{}
	stopWaitingOnce  sync.Once
	projections      map[string]map[string]*config.ProjectionConfig
	store            *response.Store
	projDefaults     *projection.Defaults
	sessions         *sessionStore
	logger           *slog.Logger
	clock            clock.Clock
	daemonAuthToken  string
	providerRegistry *provider.Registry
	// Held across each add_server, remove_server and config check of one name, so its saved and live states agree.
	serverNames nameLocks
	// Lock ordering: serverNames → persistMu → u.mu → stateMu → logins.mu; upstreamSet.mu and the
	// goroutineGroups are leaves.
	stateMu    sync.RWMutex
	persistMu  sync.Mutex
	logins     *logins
	reloadLoop backgroundLoop
	configPage *configui.Manager
}

func (s *Server) ToolCount(serverName string) int {
	return s.reg.ToolCount(serverName)
}

func (s *Server) Close() {
	s.reloadLoop.stop()
	s.ReleaseShutdownHolds()
	s.logins.close()
	upstreams := s.upstreams.close()
	for _, u := range upstreams {
		u.beginStop()
	}
	// After stopping: a finished login waits for its new incarnation's first connect.
	s.logins.wait()
	if s.configPage != nil {
		s.configPage.Close()
	}
	// Before closing connections: a token refresh lives as long as the provider registry, not an incarnation.
	s.providerRegistry.Close()
	for _, u := range upstreams {
		u.closeConn()
		u.awaitStopped()
	}
	s.sessions.closeAll()
	s.store.Close()
}

func (s *Server) snapshotUpstreams() []*upstreamServer {
	return s.upstreams.snapshot()
}

func (s *Server) snapshotConnectedUpstreams() []*upstreamServer {
	upstreams := s.upstreams.snapshot()
	return slices.DeleteFunc(upstreams, func(u *upstreamServer) bool { return u.currentConn() == nil })
}
