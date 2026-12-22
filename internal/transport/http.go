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

// SessionExpiredError is a 404 to a session-bearing request, which MCP Streamable HTTP §Session Management answers
// with re-initialize. A 400 that doesn't answer the request is treated the same, because some servers answer a session
// they no longer know with 400. A tools/call is sent again only when the 400 names the session as the problem.
type SessionExpiredError struct {
	SessionID  string
	BadRequest *HTTPStatusError
}

func (e *SessionExpiredError) Error() string {
	if e.BadRequest != nil {
		return e.BadRequest.Error()
	}
	return fmt.Sprintf("MCP session expired (session %q)", e.SessionID)
}

func (e *SessionExpiredError) Unwrap() error {
	if e.BadRequest == nil {
		return nil
	}
	return e.BadRequest
}

func (e *SessionExpiredError) safeToResend() bool {
	return e.BadRequest == nil || e.BadRequest.Method != "tools/call" || e.BadRequest.saysSessionUnknown()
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
	// ClientTimeout caps each request, reading its reply included. Zero means no cap: each request's context bounds it.
	ClientTimeout time.Duration
	// DisableRetryOnRateLimit returns a 429, or a 503 to anything but tools/call, to the caller instead of
	// retrying it. A 503 to tools/call is never retried.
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
			Timeout: cfg.ClientTimeout, BlockPrivateIPs: cfg.BlockPrivateIPs,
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

func (c *HTTPConnection) Close() error {
	c.closeMu.Lock()
	c.closed = true
	c.closeMu.Unlock()
	c.listenerCancel()
	c.listenerWG.Wait()
	return nil
}
