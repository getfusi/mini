package transport

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/getfusi/mini/internal/clock"
)

// HTTPConnection implements Connection for streamable HTTP MCP servers.
type HTTPConnection struct {
	url                     string
	serverName              string
	headers                 map[string]string
	authProvider            AuthorizationProvider
	authHeaderName          string
	disableRetryOnRateLimit bool
	client                  *http.Client
	clock                   clock.Clock
	nextID                  atomic.Int64
	sessionMu               sync.Mutex
	sessionID               string
	protocolVersion         string
	setupMu                 sync.Mutex
	eraKnown                bool
	initialized             bool
	initializedBefore       bool
	listener                *sessionListener
	// Atomic because request building reads it while a probe may hold setupMu.
	modernVersion  atomic.Pointer[string]
	modernMu       sync.RWMutex
	modernListMu   sync.Mutex
	modernHeaders  map[string][]headerParameter
	listenerCtx    context.Context
	listenerCancel context.CancelFunc
	listenerWG     sync.WaitGroup
	closeMu        sync.Mutex
	closed         bool
	toolsChanged   toolsChangedNotifier
}

// Twice the default tool_timeout, so the per-call deadline fires first; slower tools need http_client_timeout.
const defaultHTTPClientTimeout = 60 * time.Second

// SessionExpiredError is a 404 to a session-bearing request; MCP Streamable HTTP §Session Management requires re-initialize.
type SessionExpiredError struct {
	SessionID string
}

func (e *SessionExpiredError) Error() string {
	return fmt.Sprintf("MCP session expired (session %q)", e.SessionID)
}

// UnauthorizedError carries the WWW-Authenticate header from a 401 response so callers
// can distinguish an OAuth challenge (RFC 9728 §5.1) from a bare auth failure.
type UnauthorizedError struct {
	WWWAuthenticate string
}

func (e *UnauthorizedError) Error() string {
	return fmt.Sprintf("unauthorized (WWW-Authenticate: %q)", e.WWWAuthenticate)
}

type AuthorizationChallenge struct {
	StatusCode      int
	WWWAuthenticate string
}

type AuthorizationChallengeObserver interface {
	ObserveAuthorizationChallenge(AuthorizationChallenge)
}

type HTTPConnectionConfig struct {
	URL     string
	Headers map[string]string
	Clock   clock.Clock
	Client  *http.Client
	// ClientTimeout is the hard network-level deadline. Zero means 60 seconds.
	ClientTimeout time.Duration
	// DisableRetryOnRateLimit returns 429 and 503 responses to the caller instead of retrying them.
	DisableRetryOnRateLimit bool
	// BlockPrivateIPs re-checks resolved IPs at dial time, against DNS rebinding. Ignored when Client is set.
	BlockPrivateIPs bool
	ServerName      string
	AuthProvider    AuthorizationProvider
	AuthHeaderName  string
}

func NewHTTPConnection(cfg HTTPConnectionConfig) (*HTTPConnection, error) {
	if cfg.Clock == nil {
		return nil, fmt.Errorf("HTTPConnectionConfig.Clock is required")
	}
	if cfg.AuthProvider != nil && cfg.AuthHeaderName == "" {
		return nil, fmt.Errorf("HTTPConnectionConfig.AuthHeaderName is required when AuthProvider is set")
	}
	client := cfg.Client
	if client == nil {
		client = NewNoRedirectClient(NoRedirectClientOptions{
			Timeout: resolveClientTimeout(cfg.ClientTimeout), BlockPrivateIPs: cfg.BlockPrivateIPs,
		})
	}
	listenerCtx, listenerCancel := context.WithCancel(context.Background())
	return &HTTPConnection{
		url:                     cfg.URL,
		serverName:              cfg.ServerName,
		headers:                 cfg.Headers,
		authProvider:            cfg.AuthProvider,
		authHeaderName:          cfg.AuthHeaderName,
		disableRetryOnRateLimit: cfg.DisableRetryOnRateLimit,
		client:                  client,
		clock:                   cfg.Clock,
		listenerCtx:             listenerCtx,
		listenerCancel:          listenerCancel,
	}, nil
}

func resolveClientTimeout(configured time.Duration) time.Duration {
	if configured > 0 {
		return configured
	}
	return defaultHTTPClientTimeout
}

func (c *HTTPConnection) newStreamClient() *http.Client {
	// No Timeout: http.Client.Timeout covers body reads and would cut an idle SSE stream.
	return &http.Client{CheckRedirect: c.client.CheckRedirect, Transport: c.client.Transport}
}

type NoRedirectClientOptions struct {
	Timeout         time.Duration
	BlockPrivateIPs bool
}

// NewNoRedirectClient blocks redirects to prevent session token exfiltration to a different host.
func NewNoRedirectClient(opts NoRedirectClientOptions) *http.Client {
	client := &http.Client{
		Timeout: opts.Timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	if opts.BlockPrivateIPs {
		client.Transport = NewHTTPTransport(SSRFPolicy{})
	}
	return client
}

// NewHTTPTransport clones the default transport and checks every dial against policy.
func NewHTTPTransport(policy SSRFPolicy) *http.Transport {
	base, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		base = &http.Transport{}
	}
	tr := base.Clone()
	tr.DialContext = policy.DialContext()
	tr.Proxy = nil
	return tr
}

func (c *HTTPConnection) Health(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url, nil)
	if err != nil {
		return ScrubURLError(err)
	}
	for k, v := range c.headers {
		req.Header.Set(k, v)
	}
	if _, authErr := c.applyAuthProvider(ctx, req); authErr != nil {
		return authErr
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return ScrubURLError(err)
	}
	resp.Body.Close() //nolint:errcheck // the server status is checked below; Close releases the response stream
	if resp.StatusCode >= 500 {
		return fmt.Errorf("server error: %d", resp.StatusCode)
	}
	return nil
}

func (c *HTTPConnection) Close() error {
	c.closeMu.Lock()
	c.closed = true
	c.closeMu.Unlock()
	c.listenerCancel()
	c.listenerWG.Wait()
	return nil
}
