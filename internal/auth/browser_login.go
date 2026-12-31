package auth

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/oauth2"

	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/transport"
)

var ErrLoginClosed = errors.New("oauth browser login closed")

// BrowserLogin owns a callback listener and drives an OAuth2 PKCE exchange.
type BrowserLogin struct {
	callbackPort   int
	callback       *loginCallback
	server         *http.Server
	serving        sync.WaitGroup
	results        chan loginCallbackResult
	closed         chan struct{}
	closeOnce      sync.Once
	authURL        string
	oauth2Cfg      *oauth2.Config
	verifier       string
	login          Login
	flow           *oauthHTTPFlow
	exchangeCtx    context.Context
	cancelExchange context.CancelFunc
}

type BeginLoginParams struct {
	ConfigDir  string
	ServerName string
	Clock      clock.Clock
	// AfterLogin returns where the browser goes once the code is exchanged; "" keeps the success page.
	AfterLogin func() string
}

func BeginLogin(ctx context.Context, sc config.ServerConfig, p BeginLoginParams) (*BrowserLogin, error) {
	if err := refuseCleartextServer(sc); err != nil {
		return nil, err
	}
	// Bound before discovery so a busy port fails before a client is registered.
	listeners, err := listenCallback(ctx, sc.Auth)
	if errors.Is(err, syscall.EADDRINUSE) {
		return nil, callbackPortTaken(sc.Auth, config.ServerPath(p.ConfigDir, p.ServerName))
	}
	if err != nil {
		return nil, err
	}
	// A caller's config that gained a discovered client_id would read it as configured and refuse
	// the login it just made.
	sc.Auth = sc.Auth.Clone()
	resolved, resolveErr := resolveEndpoints(ctx, &sc, p)
	if resolveErr != nil {
		closeListeners(listeners)
		var noRegistration *noSelfRegistrationError
		if errors.As(resolveErr, &noRegistration) {
			return nil, noRegistration
		}
		return nil, fmt.Errorf("resolve oauth endpoints: %w", resolveErr)
	}
	resolved.afterLogin = p.AfterLogin
	login, err := startBrowserLogin(sc.Auth, listeners, resolved)
	if err != nil {
		return nil, fmt.Errorf("start oauth login: %w", err)
	}
	return login, nil
}

func callbackPortTaken(ac *config.AuthConfig, serverFile string) error {
	return &CallbackPortTakenError{Port: ResolvedCallbackPort(ac), serverFile: serverFile}
}

// CallbackPortTakenError says another listener holds the port a sign-in returns on.
type CallbackPortTakenError struct {
	Port       int
	serverFile string
}

func (e *CallbackPortTakenError) Error() string {
	return fmt.Sprintf("port %d, where mini's login returns, is in use by another app, or by a mini using another "+
		"config directory that is still waiting for its browser. Finish or cancel that login (Ctrl-C in its terminal), "+
		"or quit the other app holding the port, then try again. Setting auth.callback_port in %s moves the login "+
		"only for your own OAuth app, registered with that port's redirect URI", e.Port, e.serverFile)
}

// startBrowserLogin takes ownership of listeners, all on one port, and of resolved.flow, closing them on failure.
func startBrowserLogin(
	resolvedAuth *config.AuthConfig,
	listeners []net.Listener,
	resolved resolvedLogin,
) (*BrowserLogin, error) {
	tcpAddr, ok := listeners[0].Addr().(*net.TCPAddr)
	if !ok {
		resolved.flow.closeIdleConnections()
		closeListeners(listeners)
		return nil, fmt.Errorf("oauth callback listener has unexpected address type %T", listeners[0].Addr())
	}
	cfg, verifier, state := buildPKCEConfig(resolvedAuth, tcpAddr.Port)
	authURLParams := buildAuthURLParams{
		state: state, verifier: verifier, resourceURL: resolvedAuth.ResourceURL,
		extraAuthParams: resolvedAuth.ExtraAuthParams, agentAdded: resolved.AgentAdded,
	}
	login := &BrowserLogin{
		callbackPort: tcpAddr.Port,
		results:      make(chan loginCallbackResult, 1),
		closed:       make(chan struct{}),
		oauth2Cfg:    cfg,
		verifier:     verifier,
		login:        loginSnapshot(resolvedAuth, resolved),
		authURL:      buildAuthURL(cfg, authURLParams),
		flow:         resolved.flow,
	}
	login.serveCallback(listeners, state, resolved)
	return login, nil
}

func loginSnapshot(ac *config.AuthConfig, resolved resolvedLogin) Login {
	return Login{
		consumedChallenge: resolved.challenge,
		Resource:          ac.ResourceURL, ServerURL: resolved.ServerURL, Issuer: resolved.Issuer.Issuer,
		TokenURL: ac.TokenURL, Client: resolved.Client, Scopes: append([]string(nil), ac.Scopes...),
	}
}

func buildPKCEConfig(ac *config.AuthConfig, callbackPort int) (*oauth2.Config, string, string) {
	cfg := configFrom(ac)
	verifier := oauth2.GenerateVerifier()
	state := oauth2.GenerateVerifier()
	cfg.RedirectURL = fmt.Sprintf("http://localhost:%d%s", callbackPort, LoopbackCallbackPath)
	return cfg, verifier, state
}

func (l *BrowserLogin) AuthURL() string { return l.authURL }

// SignInSite is the host a login's authorize URL sends the browser to, so the user can see where they log in.
func SignInSite(authURL string) string {
	u, err := url.Parse(authURL)
	if err != nil || transport.DialedHost(u) == "" { // a browser may still open such a host, under another name
		return ""
	}
	site := dialedURLHost(u)
	// Agents and users read this in mini's own sentences, so a host can't add words such as "(verified)".
	if strings.ContainsFunc(site, func(r rune) bool { return !strings.ContainsRune(hostCharacters, r) }) {
		return ""
	}
	return site
}

const hostCharacters = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789.-:[]"

func (l *BrowserLogin) CallbackPort() int { return l.callbackPort }

// CallbackReceived says whether the browser has come back, so the login is exchanging or has its code.
func (l *BrowserLogin) CallbackReceived() bool { return l.callback != nil && l.callback.claimed.Load() }

// MatchesConfig returns why the login, once finished, couldn't be used with sc, or nil when it could.
func (l *BrowserLogin) MatchesConfig(sc config.ServerConfig) error { return l.login.MatchesConfig(sc) }

func (l *BrowserLogin) AsksForSavedChallengeScopes(sc config.ServerConfig, p BeginLoginParams) bool {
	saved := loadOrClearExpiredChallenge(p, sc.URL)
	if saved == nil {
		return true
	}
	for scope := range strings.FieldsSeq(parseWWWAuthParam(saved.WWWAuthenticate, "scope")) {
		if !slices.Contains(l.login.Scopes, scope) {
			return false
		}
	}
	return true
}

// Wait releases the callback port before it returns, so the next flow can bind it.
func (l *BrowserLogin) Wait(ctx context.Context) (*Login, error) {
	defer l.flow.closeIdleConnections()
	token, err := l.awaitToken(ctx)
	l.stopServing()
	if err != nil {
		return nil, err
	}
	login := l.login
	login.Token = token
	return &login, nil
}

func (l *BrowserLogin) awaitToken(ctx context.Context) (*oauth2.Token, error) {
	select {
	case result := <-l.results:
		// Close can land while the callback's exchange is in flight; a closed login must not hand
		// out a token.
		if l.isClosed() {
			return nil, ErrLoginClosed
		}
		return result.token, result.err
	case <-l.closed:
		return nil, ErrLoginClosed
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (l *BrowserLogin) exchange(code string) (*oauth2.Token, error) {
	ctx := oauthHTTPContextForClient(l.exchangeCtx, l.flow.client, l.login.Resource)
	token, err := l.oauth2Cfg.Exchange(ctx, code, oauth2.VerifierOption(l.verifier))
	if err != nil {
		return nil, fmt.Errorf(
			"exchange authorization code: %w",
			safeTokenError(err,
				tokenSecret{kind: loginCodeSecret, value: code},
				tokenSecret{kind: loginVerifierSecret, value: l.verifier},
				tokenSecret{kind: clientSecret, value: l.oauth2Cfg.ClientSecret},
			),
		)
	}
	return token, nil
}

func (l *BrowserLogin) isClosed() bool {
	select {
	case <-l.closed:
		return true
	default:
		return false
	}
}

// Close makes Wait return ErrLoginClosed unless Wait already has its token.
func (l *BrowserLogin) Close() error {
	l.closeOnce.Do(func() { close(l.closed) })
	l.stopServing()
	l.flow.closeIdleConnections()
	return nil
}

func (l *BrowserLogin) serveCallback(listeners []net.Listener, state string, resolved resolvedLogin) {
	// A browser disconnect must not abort the login's token exchange.
	l.exchangeCtx, l.cancelExchange = context.WithCancel(context.Background())
	l.callback = &loginCallback{
		want:       callbackExpectation{state: state, issuer: resolved.Issuer},
		target:     newLoginTarget(resolved.ServerName, resolved.ServerURL),
		client:     clientSourceOf(resolved.Client),
		exchange:   l.exchange,
		results:    l.results,
		afterLogin: resolved.afterLogin,
	}
	l.serve(listeners, l.callback)
}

func (l *BrowserLogin) serve(listeners []net.Listener, handler http.Handler) {
	l.server = &http.Server{
		Handler:           handler,
		ErrorLog:          log.New(io.Discard, "", 0), // net/http logs retried accept errors; a login must not print
		ReadHeaderTimeout: 30 * time.Second,
		WriteTimeout:      authRequestTimeout + 10*time.Second,
	}
	for _, listener := range listeners {
		l.serving.Go(func() {
			err := l.server.Serve(listener)
			if err != nil && !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, net.ErrClosed) {
				l.reportServeFailure(err)
			}
		})
	}
}

func (l *BrowserLogin) reportServeFailure(err error) {
	select {
	case l.results <- loginCallbackResult{err: fmt.Errorf("oauth callback server: %w", err)}:
	default: // a result already buffered wins: the login can still finish without the server
	}
}

func (l *BrowserLogin) stopServing() {
	l.cancelExchange()
	l.server.Close() //nolint:errcheck // Close can precede Serve starting; joining Serve ensures the listener is closed
	l.serving.Wait()
}
