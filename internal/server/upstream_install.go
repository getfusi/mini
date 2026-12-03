package server

import (
	"context"
	"errors"
	"fmt"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/invoke"
	"github.com/getfusi/mini/internal/registry"
	"github.com/getfusi/mini/internal/transport"
)

func (s *Server) ConnectUpstreams(servers []config.ServerConfig) {
	for _, sc := range servers {
		if sc.IsEnabled() {
			s.startConfigServer(sc)
		}
	}
}

func (s *Server) startConfigServer(sc config.ServerConfig) {
	unlock := s.serverNames.lock(sc.Name)
	defer unlock()
	if s.upstreams.get(sc.Name) != nil {
		s.logger.Info("startup connect skipped, the server is already running", "server", sc.Name)
		return
	}
	s.replace(sc.Name, s.newConfigServer(sc))
}

func (s *Server) newConfigServer(sc config.ServerConfig) *upstreamServer {
	return s.newUpstreamServer(sc, upstreamOrigin{fromConfig: true})
}

var errClosed = errors.New("mini is shutting down")

// AddUpstream connects sc and replaces whatever runs under its name. A failed connect leaves the
// name with no server.
func (s *Server) AddUpstream(ctx context.Context, sc config.ServerConfig) error {
	unlock := s.serverNames.lock(sc.Name)
	defer unlock()
	s.remove(sc.Name, retireReplaced)
	conn, toolList, err := s.openUpstream(ctx, sc)
	if err != nil {
		return err
	}
	return s.replaceConnected(s.newUpstreamServer(sc, upstreamOrigin{}), connected{conn: conn, tools: toolList})
}

func (s *Server) AddConnection(ctx context.Context, sc config.ServerConfig, conn transport.Connection) error {
	unlock := s.serverNames.lock(sc.Name)
	defer unlock()
	s.remove(sc.Name, retireReplaced)
	toolList, err := conn.ListTools(ctx)
	if err != nil {
		conn.Close() //nolint:errcheck // ListTools failure is returned; Close only releases the unregistered connection.
		return fmt.Errorf("list tools from %s: %w", sc.Name, err)
	}
	return s.replaceConnected(s.newUpstreamServer(sc, upstreamOrigin{}), connected{conn: conn, tools: toolList})
}

type connected struct {
	conn  transport.Connection
	tools transport.ToolList
}

func (s *Server) openUpstream(
	ctx context.Context,
	sc config.ServerConfig,
) (transport.Connection, transport.ToolList, error) {
	return invoke.Open(ctx, invoke.OpenParams{DialParams: invoke.DialParams{
		Logger: s.logger, Config: s.cfg, Server: sc, Clock: s.clock,
		ConfigDir: s.configDir, ProviderRegistry: s.providerRegistry,
	}})
}

// SetReconnectHook sets a callback that fires after the named server reconnects on its own, so tests needn't poll.
func (s *Server) SetReconnectHook(serverName string, fn func()) {
	u := s.upstreams.get(serverName)
	if u == nil {
		return
	}
	u.mu.Lock()
	u.onReconnect = fn
	u.mu.Unlock()
}

// IsReconnecting reports whether the named server's open loop is running.
func (s *Server) IsReconnecting(serverName string) bool {
	u := s.upstreams.get(serverName)
	return u != nil && u.isOpenLoopRunning()
}

func (s *Server) seedProjectionsIfNone(sc config.ServerConfig) {
	if sc.Projections == nil {
		return
	}
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	if s.projections[sc.Name] == nil {
		s.projections[sc.Name] = sc.Projections
	}
}

type upstreamOrigin struct {
	fromConfig bool
}

func (s *Server) newUpstreamServer(sc config.ServerConfig, origin upstreamOrigin) *upstreamServer {
	ctx, cancel := context.WithCancel(context.Background())
	perm := sc.Permissions
	sc.Permissions = nil // appliedPermissions is the only copy, since an edit changes it in place
	u := &upstreamServer{
		cfg: sc, fromConfig: origin.fromConfig, saved: withOwnAuth(sc), appliedPermissions: perm,
		holdStartedAt: s.clock.Now(), ctx: ctx, cancel: cancel, clock: s.clock,
	}
	u.refresher.startWorker = func() bool { return u.group.Go(func() { s.runToolRefreshes(u.ctx, u) }) }
	if sc.MaxPendingRequests > 0 {
		u.sem = make(chan struct{}, sc.MaxPendingRequests)
	}
	return u
}

// publishTools runs under u.mu after a not-stopped check, so a remove, which stops the incarnation first, can't race.
func (s *Server) publishTools(u *upstreamServer, defs []transport.ToolDefinition) {
	s.reg.ReplaceServer(registry.ServerParams{
		Name:            u.cfg.Name,
		Defs:            defs,
		Perm:            u.appliedPermissions,
		AliasByToolName: s.currentAliasesFor(u.cfg.Name),
	})
}

func (s *Server) currentAliasesFor(serverName string) map[string]string {
	s.stateMu.RLock()
	defer s.stateMu.RUnlock()
	return config.AliasesFromProjections(
		s.projections[serverName],
	) // walked under the lock: set_projection writes into this map
}
