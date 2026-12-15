package server

import (
	"os"
	"reflect"
	"slices"
	"time"

	"github.com/getfusi/mini/internal/auth"
	"github.com/getfusi/mini/internal/config"
)

func (s *Server) loginSavedAt(name string) time.Time {
	info, err := os.Stat(auth.TokenPath(s.configDir, name))
	if err != nil {
		return time.Time{}
	}
	return info.ModTime()
}

// applyServerFiles looks at every name each tick, so a name skipped while busy or broken is picked up once it isn't.
func (s *Server) applyServerFiles() {
	names, err := s.namesToApply()
	if err != nil {
		return // a listing error must never remove servers; the next tick tries again
	}
	for _, name := range names {
		s.applyServerFile(name)
	}
}

func (s *Server) namesToApply() ([]string, error) {
	saved, err := config.ServerNames(s.configDir)
	if err != nil {
		return nil, err
	}
	names := append(s.upstreams.names(), saved...)
	slices.Sort(names)
	return slices.Compact(names), nil
}

func (s *Server) applyServerFile(name string) {
	unlock, ok := s.serverLocks.tryLock(name)
	if !ok {
		return
	}
	defer unlock()
	s.reconcileLocked(name)
}

func (s *Server) reconcileLocked(name string) {
	s.applySaved(name, s.applySavedServer)
}

func (s *Server) applySaved(name string, start func(config.ServerConfig)) {
	sc, saved, err := s.lookupSavedServer(name)
	switch saved {
	case savedGone:
		s.removeIfRunning(name)
		s.projections.forget(name)
		s.loggedProblems.forget(name)
	case savedUnreadable:
		if err != nil {
			s.logFileProblem(name, "server config fails to load, "+s.brokenServerOutcome(name), err)
		}
	case savedStartable:
		start(sc)
	}
}

type savedState int

const (
	savedStartable savedState = iota
	savedGone
	savedUnreadable
)

func (s *Server) lookupSavedServer(name string) (config.ServerConfig, savedState, error) {
	sc, found, err := config.LookupServer(s.configDir, name)
	switch {
	case err != nil:
		return sc, savedUnreadable, err
	case !found || !sc.IsEnabled():
		return sc, savedGone, nil
	case sc.Command == "" && sc.URL == "": // an empty or half-written file decodes without error
		return sc, savedUnreadable, nil
	}
	return sc, savedStartable, nil
}

func (s *Server) removeIfRunning(name string) {
	if !s.isKnownServer(name) {
		return
	}
	s.remove(name, retireRemoved)
	s.logger.Info("server removed by config change", "server", name)
}

func (s *Server) applySavedProjections(sc config.ServerConfig) (changed bool) {
	if sc.ProjectionsErr != nil {
		s.logFileProblem(
			sc.Name,
			"projections fail to load, "+s.brokenProjectionsOutcome(sc.Name),
			sc.ProjectionsErr.Err,
		)
		return false
	}
	s.loggedProblems.forget(sc.Name)
	if !s.projections.setAll(sc.Name, sc.Projections) {
		return false
	}
	s.logger.Info("projections reloaded", "server", sc.Name)
	return true
}

func (s *Server) applySavedServer(sc config.ServerConfig) {
	// Set before a replace, so the old server is never republished under the new rules.
	rulesChanged := s.applySavedProjections(sc)
	switch {
	case !s.isKnownServer(sc.Name):
		s.logger.Info("server added by config change", "server", sc.Name)
		s.replace(sc.Name, s.newUpstreamServer(sc))
	case s.settingsChanged(sc):
		s.logger.Info("reconnecting server with its changed settings", "server", sc.Name)
		s.replace(sc.Name, s.newUpstreamServer(sc))
	case s.loginSavedSinceAuthFailed(sc.Name):
		s.logger.Info("reconnecting server with its saved login", "server", sc.Name)
		s.logins.cancel(sc.Name, errLoginSavedAnother)
		s.replace(sc.Name, s.newUpstreamServer(sc))
	default:
		s.applyPermissions(sc)
		if rulesChanged {
			s.republishServerTools(sc.Name)
		}
	}
}

// A login this daemon runs replaces the server itself; this catches logins saved outside it or while the file was unreadable.
func (s *Server) loginSavedSinceAuthFailed(name string) bool {
	u := s.upstreams.get(name)
	if u == nil {
		return false
	}
	_, needsLogin := u.startupState(s.clock.Now()).status.(needsLoginStatus)
	return needsLogin && s.loginSavedAt(name).After(u.loginSavedAtFailure())
}

func (s *Server) settingsChanged(sc config.ServerConfig) bool {
	u := s.upstreams.get(sc.Name)
	return u != nil && !sameSettings(u.savedSettings(), sc)
}

func (u *upstreamServer) loginSavedAtFailure() time.Time {
	u.mu.RLock()
	defer u.mu.RUnlock()
	return u.loginSavedAt
}

func (u *upstreamServer) savedSettings() config.ServerConfig {
	u.mu.RLock()
	defer u.mu.RUnlock()
	saved := u.saved
	if saved.Auth == nil {
		saved.Auth = u.detectedAuth
	}
	return saved
}

func sameSettings(a, b config.ServerConfig) bool {
	for _, sc := range []*config.ServerConfig{&a, &b} {
		// these apply without a reconnect, and UnsetEnv only explains a failure
		sc.Projections, sc.ProjectionsErr, sc.UnsetEnv, sc.Enabled, sc.Permissions = nil, nil, nil, nil, nil
	}
	// Fields added later compare too: a needless reconnect costs seconds, a missed edit leaves old
	// settings running.
	return reflect.DeepEqual(a, b)
}
