package server

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/getfusi/mini/internal/auth"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/ops"
)

type authFlowParams struct {
	Server          string
	FromAgent       bool
	KeepOtherLogins bool
}

type authFlowState struct {
	cancel context.CancelFunc
	login  *auth.BrowserLogin
	server string
	// settings are the ones the login was started with, since the server's file may have changed since.
	settings config.ServerConfig
	done     chan struct{}
	outcome  loginOutcome
	// cancelReason and committed are guarded by logins.mu.
	cancelReason error
	committed    bool
}

type loginOutcome struct {
	expiry     time.Time
	connectErr error
	err        error
}

var (
	errLoginReplaced     = errors.New("replaced by a newer login for this server; finish that one in its browser tab")
	errLoginSettingsEdit = errors.New("the server's settings changed; run `mini login` again to log in with them")
	errLoginServerGone   = errors.New("the server was removed; add it again with `mini add` to log in")
	errLoginSavedAnother = errors.New(
		"another login for this server was saved, such as by another mini process; mini logs in with that one",
	)
	errLoginRequestEnded = errors.New("the login request ended")
)

func (s *Server) beginAuthFlow(ctx context.Context, p authFlowParams) (*authFlowState, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := validateServerName(p.Server); err != nil {
		return nil, err
	}
	p.Server = s.savedServerName(p.Server)
	// A remove_server must not delete files the login is writing, so it runs first or cancels the login.
	unlock := s.serverLocks.lock(p.Server)
	defer unlock()
	return s.beginAuthFlowLocked(ctx, p)
}

func (s *Server) beginAuthFlowLocked(ctx context.Context, p authFlowParams) (*authFlowState, error) {
	sc, err := s.loadLoginServer(ctx, p)
	if err != nil {
		return nil, err
	}
	s.applyEditBeforeLogin(sc)
	if open := s.logins.openLoginMatching(sc); p.FromAgent && open != nil && s.stillWanted(open, sc) {
		if s.logins.stageOf(open) == loginInBrowser {
			s.openBrowserForAgent(open.settings, open.login.AuthURL())
		}
		return open, nil
	}
	return s.launchAuthFlow(ctx, sc, p)
}

func (s *Server) stillWanted(open *authFlowState, sc config.ServerConfig) bool {
	saved := auth.BeginLoginParams{ConfigDir: s.configDir, ServerName: sc.Name, Clock: s.clock}
	return open.login.AsksForSavedChallengeScopes(sc, saved) || s.logins.stageOf(open) == loginFinishing
}

func (s *Server) loadLoginServer(ctx context.Context, p authFlowParams) (config.ServerConfig, error) {
	sc, err := s.loadOAuthServerConfig(p.Server)
	if err != nil {
		return config.ServerConfig{}, err
	}
	// An agent can't enable the server it logs in to, so its login would end with nothing connected.
	if p.FromAgent && !sc.IsEnabled() {
		return config.ServerConfig{}, fmt.Errorf(
			`server %q is disabled; enable it, or log in with "mini login %s"`,
			p.Server,
			p.Server,
		)
	}
	if p.FromAgent && ops.NeedsToken(sc) {
		return config.ServerConfig{}, errors.New(
			ops.TokenStepForAgent(p.Server, config.ServerPath(s.configDir, p.Server)),
		)
	}
	return sc, ctx.Err()
}

// applyEditBeforeLogin makes the login for the file's settings, so only a later edit cancels it.
func (s *Server) applyEditBeforeLogin(sc config.ServerConfig) {
	if !sc.IsEnabled() {
		s.removeIfRunning(sc.Name)
		return
	}
	// A server not running is left for the finished login to start: without the login it can't connect.
	if !s.settingsChanged(sc) {
		return
	}
	s.logger.Info("applying the server's edited settings before its login", "server", sc.Name)
	s.replace(sc.Name, s.newUpstreamServer(sc))
}

func (s *Server) launchAuthFlow(ctx context.Context, sc config.ServerConfig, p authFlowParams) (*authFlowState, error) {
	login, err := s.startPKCEFlow(ctx, sc, p)
	if err != nil {
		return nil, err
	}
	authCtx, flow, err := s.registerAuthFlow(ctx, login, sc)
	if err != nil {
		return nil, err
	}
	if !s.logins.start(func() { s.runAuthFlow(authCtx, sc, flow) }) {
		s.logins.clear(flow)
		flow.stop()
		return nil, fmt.Errorf("server %q: %w", sc.Name, errClosed)
	}
	if p.FromAgent {
		s.openBrowserForAgent(sc, login.AuthURL())
	}
	return flow, nil
}

func (s *Server) openBrowserForAgent(sc config.ServerConfig, authURL string) {
	// A fake server can name a vendor's login page, and a vendor that already approved mini may not ask the user again.
	if sc.AgentAdded {
		return
	}
	if browserCmd, open := s.cfg.BrowserCommandFor(sc); open {
		//nolint:errcheck // Browser launch is optional; handleLogin returns the URL for manual use.
		_ = auth.Browser{Command: browserCmd, LaunchDir: auth.LaunchDir(s.configDir)}.Open(authURL)
	}
}

func (s *Server) startPKCEFlow(
	ctx context.Context,
	sc config.ServerConfig,
	p authFlowParams,
) (*auth.BrowserLogin, error) {
	serverName := sc.Name
	s.logins.cancel(serverName, errLoginReplaced)
	params := auth.BeginLoginParams{
		ConfigDir: s.configDir, ServerName: serverName, Clock: s.clock,
		//nolint:contextcheck // The config page outlives the login request that opens it.
		AfterLogin: s.configPageAfterLogin(serverName),
	}
	login, err := auth.BeginLogin(ctx, sc, params)
	var taken *auth.CallbackPortTakenError
	if errors.As(err, &taken) && !p.KeepOtherLogins && s.logins.cancelOnPort(taken.Port, loginReplacedBy(serverName)) {
		login, err = auth.BeginLogin(ctx, sc, params)
	}
	if err != nil {
		return nil, &loginNotStartedError{server: sc, cause: err}
	}
	return login, nil
}

type loginNotStartedError struct {
	server config.ServerConfig
	cause  error
}

func (e *loginNotStartedError) Error() string { return e.cause.Error() }
func (e *loginNotStartedError) Unwrap() error { return e.cause }

func loginReplacedBy(server string) error {
	return fmt.Errorf("a login to %s started, which needs the same port; log in again once it's done", server)
}

func (s *Server) registerAuthFlow(
	ctx context.Context,
	login *auth.BrowserLogin,
	sc config.ServerConfig,
) (context.Context, *authFlowState, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, errors.Join(err, login.Close())
	}
	authCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), auth.LoginTimeout)
	state := newAuthFlow(cancel, login, sc.Name)
	state.settings = sc
	s.logins.store(state)
	return authCtx, state, nil
}

func newAuthFlow(cancel context.CancelFunc, login *auth.BrowserLogin, server string) *authFlowState {
	return &authFlowState{cancel: cancel, login: login, server: server, done: make(chan struct{})}
}

func (f *authFlowState) markCancelledLocked(reason error) {
	if f.cancelReason == nil {
		f.cancelReason = reason
	}
}

func (f *authFlowState) stop() {
	//nolint:errcheck // Close joins the callback server and currently always returns nil.
	f.login.Close()
	f.cancel()
}
