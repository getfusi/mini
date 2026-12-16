package provider

import (
	"context"
	"fmt"
	"sync"

	"github.com/getfusi/mini/internal/auth"
	"github.com/getfusi/mini/internal/transport"
)

type Registry struct {
	mu                   sync.Mutex
	m                    map[string]*registryEntry
	ctx                  context.Context
	cancel               context.CancelFunc
	reportPersistFailure func(serverName string, err error)
}

type registryEntry struct {
	provider *tokenProvider
	identity providerIdentity
	cancel   context.CancelFunc
}

type providerIdentity struct {
	agentAdded bool
	serverName string
	configDir  string
	serverURL  string
}

func NewRegistry() *Registry {
	return NewRegistryReportingPersistFailures(nil)
}

// NewRegistryReportingPersistFailures is NewRegistry whose providers also call report when they renew a
// login but can't persist it, so a one-shot command can tell its user the next one may need a login.
func NewRegistryReportingPersistFailures(report func(serverName string, err error)) *Registry {
	ctx, cancel := context.WithCancel(context.Background())
	return &Registry{m: make(map[string]*registryEntry), ctx: ctx, cancel: cancel, reportPersistFailure: report}
}

func (c *Registry) Close() {
	c.cancel()
}

// GetOrCreate returns the provider registered for params.ServerName, creating it on first use.
// It errors if the server identity or provenance changed; AuthConfig drift is ignored because the provider owns it.
func (c *Registry) GetOrCreate(params Params) (transport.AuthorizationProvider, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.m[params.ServerName]; ok {
		if !e.identity.matches(params) {
			return nil, fmt.Errorf(
				"server %q OAuth configuration changed; restart mini to reconfigure",
				params.ServerName,
			)
		}
		return e.provider, nil
	}
	lifetime, cancel := context.WithCancel(c.ctx)
	params.Lifetime = lifetime
	params.ReportPersistFailure = c.reportPersistFailure
	tp, err := buildTokenProvider(params)
	if err != nil {
		cancel()
		return nil, err
	}
	c.m[params.ServerName] = &registryEntry{provider: tp, identity: identityFrom(params), cancel: cancel}
	return tp, nil
}

// Forget drops the server's provider, so the next GetOrCreate for the name starts from disk.
// It returns once the old provider's in-flight refresh or commit has finished, and that
// provider never authorizes or saves a token again.
func (c *Registry) Forget(serverName string) {
	c.mu.Lock()
	e := c.m[serverName]
	delete(c.m, serverName)
	c.mu.Unlock()
	if e == nil {
		return
	}
	e.cancel()
	e.provider.retire()
}

// LoginRevoked reports whether serverName's authorization server rejected its refresh token, so the
// server needs a new login even while it stays connected. It never waits on a refresh in flight.
func (c *Registry) LoginRevoked(serverName string) bool {
	c.mu.Lock()
	e := c.m[serverName]
	c.mu.Unlock()
	return e != nil && e.provider.loginRevoked()
}

// CommitAuthorizedToken saves login and, if the server already has a provider, installs it there.
func (c *Registry) CommitAuthorizedToken(params Params, login *auth.Login) error {
	if err := login.MatchesConfig(configuredServer(params)); err != nil {
		return fmt.Errorf("refuse OAuth login for other settings: %w", err)
	}

	c.mu.Lock()
	e := c.m[params.ServerName]
	if e != nil && !e.identity.matches(params) {
		c.mu.Unlock()
		return fmt.Errorf("server %q OAuth identity changed; refusing trusted commit", params.ServerName)
	}
	c.mu.Unlock()
	if e != nil {
		return e.provider.commitBrowserLogin(configuredServer(params), login)
	}
	return auth.SaveLogin(params.ConfigDir, params.ServerName, login)
}

func identityFrom(p Params) providerIdentity {
	return providerIdentity{
		serverName: p.ServerName,
		configDir:  p.ConfigDir,
		serverURL:  p.ServerURL,
		agentAdded: p.AgentAdded,
	}
}

func (a providerIdentity) matches(p Params) bool {
	return a.serverName == p.ServerName && a.configDir == p.ConfigDir && a.serverURL == p.ServerURL &&
		a.agentAdded == p.AgentAdded
}
