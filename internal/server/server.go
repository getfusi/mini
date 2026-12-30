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
	projections      *serverProjections
	store            *response.Store
	readFilters      *filterRunner
	projDefaults     *projection.Defaults
	sessions         *sessionStore
	sessionsByFolder *sessionStore
	logger           *slog.Logger
	clock            clock.Clock
	daemonAuthToken  string
	providerRegistry *provider.Registry
	// Held across each change that writes one name's saved file or replaces its running server, so the two agree.
	serverLocks nameLocks
	// Lock ordering: serverLocks → u.mu → logins.mu; upstreamSet.mu, the projections', loggedProblems' and
	// registry's locks and the goroutineGroups are leaves.
	logins         *logins
	loggedProblems loggedProblems
	reloadLoop     backgroundLoop
	configPage     *configui.Manager
	isCatalogLogin func(url string) bool // a field so a test can list a local fake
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
	s.closeConnections(upstreams)
	s.store.Close()
}

func (s *Server) closeConnections(upstreams []*upstreamServer) {
	var closing sync.WaitGroup
	closing.Go(s.sessions.closeAll)
	closing.Go(s.sessionsByFolder.closeAll)
	inParallel(slices.Values(upstreams), func(u *upstreamServer) {
		u.closeConn()
		u.awaitStopped()
	})
	closing.Wait()
}
