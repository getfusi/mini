package server

import (
	"context"
	"errors"
	"fmt"

	"github.com/getfusi/mini/internal/auth"
	"github.com/getfusi/mini/internal/auth/provider"
	"github.com/getfusi/mini/internal/config"
)

var errLoginCancelled = errors.New("login cancelled")

func (s *Server) runAuthFlow(ctx context.Context, sc config.ServerConfig, flow *authFlowState) {
	defer flow.cancel()
	defer s.logins.clear(flow)
	flow.finish(s.awaitAuthAndReplace(ctx, sc, flow))
}

func (f *authFlowState) finish(outcome loginOutcome) {
	f.outcome = outcome
	close(f.done)
}

func (s *Server) awaitAuthAndReplace(ctx context.Context, sc config.ServerConfig, flow *authFlowState) loginOutcome {
	name := sc.Name
	savedLogin, err := flow.login.Wait(ctx)
	if err != nil {
		s.logger.Error("oauth flow failed", "server", name, "err", err)
		return loginOutcome{err: s.logins.cancelledOr(flow, fmt.Errorf("auth flow: %w", err))}
	}
	attempt, err := s.commitAndReplace(sc, flow, savedLogin)
	if errors.Is(err, errLoginCancelled) {
		return loginOutcome{err: s.logins.cancelledOr(flow, err)}
	}
	if err != nil {
		s.logger.Error("commit oauth token failed", "server", name, "err", err)
		return loginOutcome{err: fmt.Errorf("save login: %w", err)}
	}
	outcome := loginOutcome{expiry: savedLogin.Token.Expiry}
	if attempt != nil {
		outcome.connectErr = attempt.wait()
	}
	return outcome
}

func (s *Server) commitAndReplace(
	sc config.ServerConfig,
	flow *authFlowState,
	login *auth.Login,
) (*firstAttempt, error) {
	name := sc.Name
	// Across commit and replace, so the watcher can't see the new token and replace the server in between.
	unlock := s.serverLocks.lock(name)
	defer unlock()
	if !s.logins.beginCommit(flow) {
		return nil, errLoginCancelled
	}
	if err := s.providerRegistry.CommitAuthorizedToken(s.providerParamsFor(sc), login); err != nil {
		return nil, err
	}
	// Cleared after the replace, so the config page shows the login until the next incarnation is in.
	attempt := s.replaceAfterLogin(name)
	s.logins.clear(flow)
	return attempt, nil
}

// replaceAfterLogin replaces even an unchanged server, so a fresh provider loads the saved token.
func (s *Server) replaceAfterLogin(name string) (attempt *firstAttempt) {
	changed := s.applySaved(name, func(sc config.ServerConfig) bool {
		attempt = s.replaceReportingFirstAttempt(name, s.newUpstreamServer(sc))
		s.logger.Info("reconnecting after auth", "server", name)
		return true
	})
	if changed {
		s.notifyAllSessions()
	}
	return attempt
}

func (s *Server) providerParamsFor(sc config.ServerConfig) provider.Params {
	return provider.Params{
		AuthConfig: sc.Auth,
		AgentAdded: sc.AgentAdded,
		ConfigDir:  s.configDir,
		ServerName: sc.Name,
		ServerURL:  sc.URL,
		Clock:      s.clock,
	}
}
