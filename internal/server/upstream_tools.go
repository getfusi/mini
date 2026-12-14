package server

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"time"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/registry"
	"github.com/getfusi/mini/internal/transport"
)

// Some upstreams take well over 30 seconds to list their tools. A refresh that outlasts the
// discovery wait still publishes, and agents learn of the new list through list_changed.
const refreshTimeout = 60 * time.Second

// Codex gives each server 30 seconds to start and list its tools, so a discovery read answers
// within that, startup hold included, and serves the list it has.
const discoveryWait = 25 * time.Second

func (s *Server) attachNotificationHandler(u *upstreamServer, conn transport.Connection) {
	source, ok := conn.(transport.NotificationSource)
	if !ok {
		return
	}
	source.SetNotificationHandler(func(notification transport.Notification) {
		if notification.Method == transport.NotificationToolsChanged {
			s.requestToolRefresh(u, conn)
		}
	})
}

func (s *Server) requestToolRefresh(u *upstreamServer, conn transport.Connection) {
	if s.isCurrentUpstreamConn(u, conn) {
		u.refresher.request()
	}
}

func (s *Server) awaitCurrentToolLists(ctx context.Context) error {
	wait, cancel := context.WithTimeout(ctx, discoveryWait)
	defer cancel()
	if err := s.waitForStartup(ctx); err != nil {
		return err
	}
	s.awaitFreshToolLists(wait, s.snapshotConnectedUpstreams())
	return ctx.Err()
}

func (s *Server) awaitFreshToolLists(wait context.Context, upstreams []*upstreamServer) {
	refreshes := make([]<-chan struct{}, 0, len(upstreams))
	for _, u := range upstreams {
		refreshes = append(refreshes, u.refresher.refreshIfStale(s.clock.Now()))
	}
	for _, done := range refreshes {
		select {
		case <-done:
		case <-wait.Done():
			return
		case <-s.stopWaiting:
			return
		}
	}
}

func (s *Server) runToolRefreshes(ctx context.Context, u *upstreamServer) {
	for u.refresher.next() {
		if err := s.refreshTools(ctx, u); err != nil && !errors.Is(err, context.Canceled) {
			s.logger.Warn("refresh upstream tools failed", "server", u.cfg.Name, "err", err)
		}
	}
}

func (s *Server) refreshTools(ctx context.Context, u *upstreamServer) error {
	conn := s.currentUpstreamConn(u)
	if conn == nil {
		return context.Canceled
	}
	ctx, cancel := context.WithTimeout(ctx, refreshTimeout)
	defer cancel()
	toolList, err := conn.ListTools(ctx)
	if err != nil {
		if transport.IsConnectionError(err) {
			s.maybeReconnect(u, markConnError(err))
		}
		return err
	}
	if !s.publishRefreshedTools(u, conn, toolList) {
		return context.Canceled
	}
	return nil
}

func (s *Server) publishRefreshedTools(
	u *upstreamServer,
	conn transport.Connection,
	toolList transport.ToolList,
) bool {
	u.mu.Lock()
	if !s.isCurrentUpstreamConnLocked(u, conn) {
		u.mu.Unlock()
		return false
	}
	changed := !reflect.DeepEqual(u.lastDefs, toolList.Tools)
	u.adoptToolList(toolList)
	s.publishTools(u, toolList.Tools)
	u.mu.Unlock()
	if changed {
		s.notifyAllSessions()
	}
	return true
}

func (s *Server) currentUpstreamConn(u *upstreamServer) transport.Connection {
	u.mu.RLock()
	defer u.mu.RUnlock()
	if s.isCurrentUpstreamConnLocked(u, u.conn) {
		return u.conn
	}
	return nil
}

func (s *Server) isCurrentUpstreamConn(u *upstreamServer, conn transport.Connection) bool {
	u.mu.RLock()
	defer u.mu.RUnlock()
	return s.isCurrentUpstreamConnLocked(u, conn)
}

func (s *Server) isCurrentUpstreamConnLocked(u *upstreamServer, conn transport.Connection) bool {
	if conn == nil || u.group.Stopped() || u.conn != conn {
		return false
	}
	return s.upstreams.get(u.cfg.Name) == u
}

func (u *upstreamServer) adoptToolList(toolList transport.ToolList) {
	u.lastDefs = toolList.Tools
	u.refresher.published(toolList.Freshness)
}

func (u *upstreamServer) offers(tool string) bool {
	u.mu.RLock()
	defer u.mu.RUnlock()
	return slices.ContainsFunc(u.lastDefs, func(def transport.ToolDefinition) bool { return def.Name == tool })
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

func (s *Server) reapplyAliases() {
	for _, u := range s.snapshotUpstreams() {
		u.republishTools(s)
	}
}

func (u *upstreamServer) republishTools(s *Server) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.lastDefs != nil && !u.group.Stopped() {
		s.publishTools(u, u.lastDefs)
	}
}

func (s *Server) applyPermissions(sc config.ServerConfig) (visibleChanged bool) {
	u := s.upstreams.get(sc.Name)
	if u == nil || !u.fromConfig {
		return false
	}
	return u.setPermissions(s, sc.Permissions)
}

func (u *upstreamServer) setPermissions(s *Server, perm *config.PermissionsConfig) (visibleChanged bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.group.Stopped() || reflect.DeepEqual(u.appliedPermissions, perm) {
		return false
	}
	previous := u.appliedPermissions
	u.appliedPermissions = perm
	if u.lastDefs == nil {
		return false
	}
	s.publishTools(u, u.lastDefs)
	return hidesDiffer(u.lastDefs, previous, perm)
}

func hidesDiffer(defs []transport.ToolDefinition, a, b *config.PermissionsConfig) bool {
	return slices.ContainsFunc(defs, func(def transport.ToolDefinition) bool {
		return a.Hides(def.Name) != b.Hides(def.Name)
	})
}
