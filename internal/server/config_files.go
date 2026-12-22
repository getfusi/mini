package server

import (
	"maps"
	"os"
	"reflect"
	"slices"
	"sync"
	"time"

	"github.com/getfusi/mini/internal/auth"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/transport"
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
	s.applyEachServerFile() //nolint:errcheck // a listing error must never remove servers; the next tick tries again
}

func (s *Server) applyEachServerFile() (busy []string, _ error) {
	names, err := s.namesToApply()
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		if !s.applyServerFile(name) {
			busy = append(busy, name)
		}
	}
	return busy, nil
}

func (s *Server) reloadServerFiles() (any, error) {
	busy, err := s.applyEachServerFile()
	if err != nil {
		return nil, err
	}
	servers, err := config.LoadServers(s.configDir)
	if err != nil {
		return nil, err
	}
	loaded := projectionCounts(loadedProjections(servers.Loaded))
	maps.DeleteFunc(loaded, func(name string, _ int) bool { return slices.Contains(busy, name) })
	result := buildReloadResult(servers, loaded)
	if len(busy) > 0 {
		result["ok"], result["not_reloaded"], result["message"] = false, busy, busyServersMessage
	}
	return result, nil
}

const busyServersMessage = "the servers in not_reloaded are busy, for example starting a login; " +
	"their files apply on their own within seconds once they're free"

func buildReloadResult(servers config.Servers, fresh map[string]int) map[string]any {
	result := map[string]any{
		"ok":     !servers.HasProblems(),
		"loaded": fresh,
	}
	if servers.HasProblems() {
		result["source_errors"] = sourceErrorTexts(servers.Problems())
	}
	return result
}

func sourceErrorTexts(problems []config.SourceError) []string {
	texts := make([]string, len(problems))
	for i, se := range problems {
		texts[i] = transport.RedactedError(se.Err).Error()
	}
	slices.Sort(texts)
	return texts
}

func loadedProjections(servers []config.ServerConfig) map[string]map[string]*config.ProjectionConfig {
	projections := make(map[string]map[string]*config.ProjectionConfig, len(servers))
	for _, sc := range servers {
		if sc.Projections != nil {
			projections[sc.Name] = sc.Projections
		}
	}
	return projections
}

func projectionCounts(projections map[string]map[string]*config.ProjectionConfig) map[string]int {
	counts := make(map[string]int, len(projections))
	for serverName, tools := range projections {
		counts[serverName] = len(tools)
	}
	return counts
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

func (s *Server) applyServerFile(name string) (applied bool) {
	unlock, ok := s.serverLocks.tryLock(name)
	if !ok {
		return false
	}
	defer unlock()
	s.reconcileLocked(name)
	return true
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
		s.startWithSavedRules(sc, start)
	}
}

func (s *Server) startWithSavedRules(sc config.ServerConfig, start func(config.ServerConfig)) {
	// Rules go live before start, so a server it connects publishes its first tool list under them.
	rulesChanged := s.applySavedProjections(sc)
	start(sc)
	if rulesChanged {
		s.republishServerTools(sc.Name)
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
	if !s.projections.setServer(sc.Name, sc.Projections) {
		return false
	}
	if s.isKnownServer(sc.Name) {
		s.logger.Info("projections reloaded", "server", sc.Name)
	}
	return true
}

type loggedProblems struct {
	mu       sync.Mutex
	byServer map[string]string
}

func (l *loggedProblems) recordIfNew(name, problem string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.byServer[name] == problem {
		return false
	}
	if l.byServer == nil {
		l.byServer = make(map[string]string)
	}
	l.byServer[name] = problem
	return true
}

func (l *loggedProblems) forget(name string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.byServer, name)
}

func (s *Server) logFileProblem(name, message string, err error) {
	if !s.loggedProblems.recordIfNew(name, err.Error()) {
		return
	}
	s.logger.Warn(message, "server", name, "path", s.serverFilePath(name), "err", err)
}

func (s *Server) serverFilePath(name string) string {
	if file, err := config.FindServerFile(s.configDir, name); err == nil {
		return file.Path
	}
	return config.ServerPath(s.configDir, name)
}

func (s *Server) brokenServerOutcome(name string) string {
	if s.isKnownServer(name) {
		return "keeping the config it last loaded"
	}
	return "skipping the server"
}

func (s *Server) brokenProjectionsOutcome(name string) string {
	if s.projections.has(name) {
		return "keeping the server's previous projections"
	}
	return "the server has no projections until the file loads"
}

func (s *Server) applySavedServer(sc config.ServerConfig) {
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
