package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/configui"
	"github.com/getfusi/mini/internal/transport"
)

type configPageBackend struct{ s *Server }

func (b configPageBackend) Server(name string) (configui.ServerView, error) {
	name = b.s.savedServerName(name)
	view, known := b.s.configPageView(name, true)
	if !known {
		return configui.ServerView{}, configui.ErrUnknownServer
	}
	b.s.describeSavedSettings(&view)
	return view, nil
}

func (b configPageBackend) ApplyPermissions(name string, req configui.ApplyRequest) (configui.ServerView, error) {
	s := b.s
	if err := validateServerName(name); err != nil {
		return configui.ServerView{}, configui.ErrUnknownServer
	}
	name = s.savedServerName(name)
	unlock := s.serverLocks.lock(name)
	err := s.savePermissions(name, req)
	if err == nil {
		// Do it under the lock, so the reload loop has nothing left to apply.
		s.reconcileLocked(name)
	}
	unlock()
	s.notifyIfToolsChanged()
	if err != nil {
		return configui.ServerView{}, err
	}
	return b.Server(name)
}

func (s *Server) savePermissions(name string, req configui.ApplyRequest) error {
	_, err := config.EditServerFile(
		s.configDir, name, func(file *config.ServerConfig) (config.ServerFileChange, error) {
			names := s.toolNames(name, file)
			switch {
			case !file.Permissions.SameAs(req.Loaded):
				return config.ServerFileChange{}, configui.ErrChangedSinceLoad
			case !names.known:
				return config.ServerFileChange{}, configui.ErrNotConnected
			}
			updated := file.Permissions.Updated(config.PermissionsUpdate{
				NewTools: req.NewTools, Tools: req.Tools, Remove: req.Remove, ServerTools: names.upstreamNames(),
			})
			return config.ServerFileChange{Permissions: &updated}, nil
		})
	switch {
	case err == nil, errors.Is(err, configui.ErrChangedSinceLoad), errors.Is(err, configui.ErrNotConnected):
		return err
	case errors.Is(err, fs.ErrNotExist):
		return configui.ErrUnknownServer
	case errors.Is(err, config.ErrServerFileInvalid):
		return configui.ErrFileHasMistake
	}
	return fmt.Errorf("%w %s: %w", configui.ErrCannotSave, config.ServerPath(s.configDir, name), err)
}

func (s *Server) describeSavedSettings(view *configui.ServerView) {
	// Show the file's settings over the ones in use, because the file is what Apply changes.
	sc, found, err := config.LookupServer(s.configDir, view.Name)
	if err != nil && s.isKnownServer(view.Name) {
		view.ConfigProblem = &configui.ConfigProblem{Detail: problemDetail(view.ConfigFile, err), UsesPrevious: true}
	}
	if err != nil || !found {
		return
	}
	view.Permissions = sc.Permissions.Updated(config.PermissionsUpdate{})
	for i := range view.Tools {
		view.Tools[i].Permission = sc.Permissions.For(view.Tools[i].Name)
	}
	if se := sc.ProjectionsErr; se != nil {
		view.ConfigProblem = &configui.ConfigProblem{
			OnlyTrimmingRules: true,
			Rule:              transport.RedactURLs(se.Rule),
			Detail:            problemDetail(view.ConfigFile, se.Err),
			UsesPrevious:      s.projections.has(sc.Name),
		}
	}
}

func problemDetail(file string, err error) string {
	return transport.RedactURLs(strings.ReplaceAll(err.Error(), file, filepath.Base(file)))
}

func (s *Server) configPageAfterLogin(name string) func() string {
	if s.configPage == nil {
		return nil
	}
	return func() string { return s.configPage.OpenAfterLogin(name) }
}

func (s *Server) configPageView(name string, withTools bool) (configui.ServerView, bool) {
	view := configui.ServerView{
		Name:       name,
		ConfigFile: config.ServerPath(s.configDir, name),
		Host:       s.configPageHost(name),
	}
	switch s.logins.stage(name) {
	case loginInBrowser:
		view.State = configui.StateLoggingIn
		return view, true
	case loginFinishing:
		// the running incarnation's state is about to go: the page must keep polling, not stop on it
		view.State = configui.StateConnecting
		return view, true
	case loginNone:
	}
	if u := s.upstreams.get(name); u != nil {
		u.describeForConfigPage(&view, s.clock.Now(), withTools)
		// A connection outlives its login: agents' calls fail once the refresh token is rejected.
		view.LoginRevoked = view.State == configui.StateReady && s.providerRegistry.LoginRevoked(name)
		return view, true
	}
	return view, s.describeServerFile(&view)
}

func (u *upstreamServer) describeForConfigPage(view *configui.ServerView, now time.Time, withTools bool) {
	u.mu.RLock()
	defer u.mu.RUnlock()
	view.Permissions = u.appliedPermissions.Updated(config.PermissionsUpdate{})
	switch status := u.startupStateLocked(now).status.(type) {
	case connectedStatus:
		view.State = configui.StateReady
		if withTools {
			view.Tools = configPageTools(u.toolDefs, u.appliedPermissions)
		}
	case connectingStatus:
		view.State = configui.StateConnecting
		describeConnectError(view, u.cfg, u.lastConnectErr)
	case delayedStatus:
		view.State, view.Retrying = configui.StateConnecting, true
		describeConnectError(view, u.cfg, u.lastConnectErr)
	case needsLoginStatus:
		view.State = configui.StateNeedsLogin
	case needsTokenStatus:
		view.State = configui.StateNeedsToken
	case needsEnvStatus:
		view.State, view.MissingEnv, view.ShellProfileError = configui.StateFailed, status.envVars, status.shellProblem
		view.UnsetEnvRemedy = config.UnsetEnvRemedy(status.envVars, view.ConfigFile)
	case notTrustedStatus:
		view.State, view.Untrusted = configui.StateFailed, true
	}
}

func (s *Server) describeServerFile(view *configui.ServerView) (hasFile bool) {
	sc, saved, _ := s.lookupSavedServer(view.Name) //nolint:errcheck // the page shows only that the file is unreadable
	switch saved {
	case savedStartable:
		view.State = configui.StateConnecting
	case savedUnreadable:
		view.State, view.Unreadable = configui.StateFailed, true
	case savedGone:
		if sc.IsEnabled() { // a missing file decodes as the zero config, which is enabled
			return false
		}
		view.State = configui.StateDisabled
	}
	return true
}

func (s *Server) configPageHost(name string) string {
	if u := s.upstreams.get(name); u != nil {
		u.mu.RLock()
		defer u.mu.RUnlock()
		return serverHost(u.cfg.URL)
	}
	sc, _, _ := s.lookupSavedServer(name) //nolint:errcheck // an unreadable file has no host to show
	return serverHost(sc.URL)
}

func serverHost(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	return u.Host
}

func configPageTools(defs []transport.ToolDefinition, perm *config.PermissionsConfig) []configui.Tool {
	tools := make([]configui.Tool, 0, len(defs))
	for _, def := range defs {
		tools = append(tools, configui.Tool{
			Name:         def.Name,
			Title:        toolTitle(def.Title),
			Description:  def.Description,
			Annotations:  def.Annotations,
			InputSchema:  def.InputSchema,
			OutputSchema: def.OutputSchema,
			Permission:   perm.For(def.Name),
		})
	}
	return tools
}

func toolTitle(raw json.RawMessage) string {
	var title string
	json.Unmarshal(raw, &title) //nolint:errcheck // a missing or non-string title shows as none
	return title
}

const maxConnectErrorRunes = 300

func describeConnectError(view *configui.ServerView, sc config.ServerConfig, err error) {
	if err == nil {
		return
	}
	if problem := commandProblem(sc, err); problem != "" {
		view.Command, view.CommandProblem = sc.Command, problem
		return
	}
	view.LastError = truncateRunes(transport.RedactedError(err).Error(), maxConnectErrorRunes)
}

func commandProblem(sc config.ServerConfig, err error) configui.CommandProblem {
	switch {
	case sc.Command == "":
		return ""
	case errors.Is(err, exec.ErrNotFound):
		return configui.CommandNotOnPath
	case errors.Is(err, fs.ErrNotExist):
		return configui.CommandMissing
	case errors.Is(err, fs.ErrPermission):
		return configui.CommandNotExecutable
	}
	return ""
}

func truncateRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
