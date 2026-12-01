package server

import (
	"reflect"
	"slices"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/transport"
)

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
