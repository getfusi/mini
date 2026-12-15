package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"time"

	"golang.org/x/oauth2"

	"github.com/spf13/cobra"

	"github.com/getfusi/mini/internal/auth"
	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/invoke"
	"github.com/getfusi/mini/internal/ops"
	"github.com/getfusi/mini/internal/transport"
)

func newAuthCmd(opts *rootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "auth NAME",
		Short: "Log in to a server in your browser",
		Args:  usageArgs(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			runAuth(opts.configDir, args[0])
			return nil
		},
	}
}

func runAuth(configDir, serverName string) {
	cfg, sc, err := loadOAuthServerAndConfig(
		context.Background(), oauthServerLookup{configDir: configDir, name: serverName, warnings: os.Stderr},
	)
	if err != nil {
		fatalf("%v", err)
	}
	interrupts := make(chan os.Signal, 1)
	signal.Notify(interrupts, os.Interrupt)
	go sayLoginCancelled(interrupts, os.Stderr, dieOfInterrupt)
	err = logIn(logInParams{
		configDir: configDir, cfg: cfg, sc: sc, out: os.Stdout, locateDaemon: daemonLocatorFor(configDir),
	})
	if err != nil {
		fatalf("%s", auth.ExplainLogin(serverName, err))
	}
}

func sayLoginCancelled(interrupts <-chan os.Signal, out io.Writer, exit func()) {
	<-interrupts
	fmt.Fprintln(out, "\nLogin cancelled.") //nolint:errcheck // the process exits next; stderr has no fallback
	exit()
}

func dieOfInterrupt() {
	signal.Reset(os.Interrupt)
	// Dying of SIGINT tells the shell it was Ctrl-C. Where it can't, on Windows or when SIGINT was ignored at
	// start (a background job), 130 says it instead.
	if self, err := os.FindProcess(os.Getpid()); err == nil {
		self.Signal(os.Interrupt) //nolint:errcheck // the exit below covers a signal that didn't land
		time.Sleep(100 * time.Millisecond)
	}
	os.Exit(130)
}

type oauthServerLookup struct {
	configDir, name string
	warnings        io.Writer
}

func loadOAuthServerAndConfig(
	ctx context.Context,
	l oauthServerLookup,
) (*config.Config, *config.ServerConfig, error) {
	cfg, sc, err := loadOneServer(l.configDir, l.name, l.warnings)
	if err != nil {
		return nil, nil, err
	}
	if ops.MayNeedOAuth(*sc) {
		sc, err = discoverOAuth(ctx, l.configDir, *sc)
		if err != nil {
			return nil, nil, err
		}
	}
	if auth.ValidateOAuthServer(l.name, *sc) != nil {
		return nil, nil, fmt.Errorf("%s doesn't sign in through a browser, so there's nothing for mini auth to do; "+
			"if it needs a token, set it in %s", l.name, config.ServerPath(l.configDir, l.name))
	}
	return cfg, sc, nil
}

// discoverOAuth finds out whether a server mini hasn't connected to yet signs in through a browser, as
// `mini status` would, so `mini auth` works right after `mini add --no-connect` or a hand-written file.
func discoverOAuth(ctx context.Context, configDir string, sc config.ServerConfig) (*config.ServerConfig, error) {
	probed, err := probeAndReload(ctx, configDir, sc)
	if err != nil {
		return nil, err
	}
	var unauthorized *transport.UnauthorizedError
	if probed.connectErr != nil && !probed.server.UsesOAuthLogin() && !errors.As(probed.connectErr, &unauthorized) {
		return nil, undiscoverableLogin(sc, config.ServerPath(configDir, sc.Name), probed.connectErr)
	}
	return &probed.server, nil
}

func undiscoverableLogin(sc config.ServerConfig, file string, connectErr error) error {
	var status *transport.HTTPStatusError
	if errors.As(connectErr, &status) {
		return fmt.Errorf("%s answered with status %d when mini checked how it signs in; check its URL in %s",
			sc.Name, status.StatusCode, file)
	}
	reason := strings.Join(strings.Fields(invoke.PlainConnectError(sc.URL, connectErr).Error()), " ")
	return fmt.Errorf("couldn't check how %s signs in: %s Its settings are in %s",
		sc.Name, strings.TrimSuffix(reason, ".")+".", file)
}

type pkceFlowParams struct {
	configDir    string
	serverName   string
	opener       func(string) error
	sc           *config.ServerConfig
	locateDaemon daemonLocator
}

type logInParams struct {
	configDir    string
	cfg          *config.Config
	sc           *config.ServerConfig
	out          io.Writer
	locateDaemon daemonLocator
}

func logIn(p logInParams) error {
	if !p.sc.IsEnabled() {
		printDisabledBeforeLogin(p.out, p.configDir, p.sc.Name)
	}
	flow := pkceFlowParamsFor(p.configDir, p.cfg, p.sc)
	flow.locateDaemon = p.locateDaemon
	result, err := doPKCEFlow(flow)
	if err != nil {
		return err
	}
	printAuthResult(p.out, p.sc.Name, result.expiry)
	if result.connectErr != "" {
		printConnectFailure(p.out, p.sc.Name, result)
	}
	return nil
}

func printDisabledBeforeLogin(out io.Writer, configDir, name string) {
	printNotice(
		out,
		"note: %s is disabled; you can log in now, but mini won't connect to it until you remove `enabled: false` from %s\n",
		name,
		config.ServerPath(configDir, name),
	)
}

func printConnectFailure(out io.Writer, name string, result loginResult) {
	if result.connectRetrying {
		printNotice(out, "mini couldn't connect to %s yet (%s) and will keep retrying; check with `mini status`\n",
			name, result.connectErr)
		return
	}
	printNotice(out, "connecting to %s failed: %s\n", name, result.connectErr)
}

func pkceFlowParamsFor(configDir string, cfg *config.Config, sc *config.ServerConfig) pkceFlowParams {
	return pkceFlowParams{configDir: configDir, serverName: sc.Name, opener: authOpener(cfg, *sc, configDir), sc: sc}
}

func doPKCEFlow(p pkceFlowParams) (loginResult, error) {
	printNotice(os.Stdout, "Authorizing %s...\n", p.serverName)
	login, err := startBrowserLogin(context.Background(), p)
	if err != nil {
		return loginResult{}, err
	}
	printNotice(os.Stdout, "Opening your browser to sign in%s. If it didn't open, go to:\n%s\n\n",
		signInAt(login.url), login.url)
	return login.wait()
}

type browserLogin struct {
	url  string
	wait func() (loginResult, error)
}

type loginResult struct {
	expiry          time.Time
	connectErr      string
	connectRetrying bool
}

func startBrowserLogin(ctx context.Context, p pkceFlowParams) (browserLogin, error) {
	if p.locateDaemon != nil {
		login, err := startDaemonLogin(ctx, p)
		if !errors.Is(err, errUseLocalLogin) {
			return login, err
		}
	}
	return startLocalLogin(ctx, p)
}

func startLocalLogin(ctx context.Context, p pkceFlowParams) (browserLogin, error) {
	ctx, cancel := context.WithTimeout(ctx, auth.LoginTimeout)
	params := auth.BeginLoginParams{ConfigDir: p.configDir, ServerName: p.serverName, Clock: clock.System()}
	login, err := auth.BeginLogin(ctx, *p.sc, params)
	if err != nil {
		cancel()
		return browserLogin{}, err
	}
	p.opener(login.AuthURL()) //nolint:errcheck // the caller shows the URL, so a failed open only costs a click
	wait := func() (loginResult, error) {
		defer cancel()
		token, err := finishBrowserLogin(ctx, login, p)
		if err != nil {
			return loginResult{}, err
		}
		return loginResult{expiry: token.Expiry}, nil
	}
	return browserLogin{url: login.AuthURL(), wait: wait}, nil
}

func finishBrowserLogin(ctx context.Context, login *auth.BrowserLogin, p pkceFlowParams) (*oauth2.Token, error) {
	defer login.Close() //nolint:errcheck // Close always returns nil
	saved, err := login.Wait(ctx)
	if err != nil {
		return nil, fmt.Errorf("auth flow: %w", err)
	}
	if err := auth.SaveLogin(p.configDir, p.serverName, saved); err != nil {
		return nil, fmt.Errorf("save login: %w", err)
	}
	return saved.Token, nil
}

func authOpener(cfg *config.Config, sc config.ServerConfig, configDir string) func(string) error {
	cmd, open := cfg.BrowserCommandFor(sc)
	if !open {
		return func(string) error { return nil }
	}
	browser := auth.Browser{Command: cmd, LaunchDir: auth.LaunchDir(configDir)}
	if cmd != "" {
		return browser.Open
	}
	return func(url string) error { return openBrowser(browser, url) }
}

func printAuthResult(out io.Writer, name string, expiry time.Time) {
	if expiry.IsZero() {
		printNotice(out, "authorized %s (no expiry)\n", name)
	} else {
		printNotice(out, "authorized %s (expires %s)\n", name, expiry.Format(time.RFC3339))
	}
}

func injectOAuthTokens(ctx context.Context, configDir string, servers []config.ServerConfig) {
	for i := range servers {
		sc := &servers[i]
		if sc.Auth == nil || sc.Auth.Type != config.AuthTypeOAuth2 {
			continue
		}
		injectToken(ctx, configDir, sc)
	}
}

func injectToken(ctx context.Context, configDir string, sc *config.ServerConfig) {
	if sc.UnsetEnv != nil {
		return // dialing reports it; a refresh now would send a ${VAR} as the client secret
	}
	login, err := auth.LoadLoginFor(configDir, *sc)
	if auth.IsNotFound(err) {
		return
	}
	if err != nil {
		printNotice(os.Stderr, "mini: %v\n", transport.ReauthorizationError(sc.Name, err))
		return
	}
	token, err := ensureValidToken(loginRefreshParams{
		ctx: ctx, configDir: configDir, server: sc, login: login,
	})
	if err != nil {
		return
	}
	auth.ApplyBearerToken(sc, token.AccessToken)
}

type loginRefreshParams struct {
	ctx       context.Context
	configDir string
	server    *config.ServerConfig
	login     *auth.Login
}

func ensureValidToken(p loginRefreshParams) (*oauth2.Token, error) {
	if p.login.Token.Valid() {
		return p.login.Token, nil
	}
	if p.login.Token.RefreshToken == "" {
		printNotice(os.Stderr, "mini: token for %s is expired — run: mini auth %s\n", p.server.Name, p.server.Name)
		return nil, fmt.Errorf("expired")
	}
	return refreshAndSaveLogin(p)
}

func refreshAndSaveLogin(p loginRefreshParams) (*oauth2.Token, error) {
	refreshed, err := auth.Refresh(p.ctx, auth.RefreshParams{Server: *p.server, Login: p.login})
	if err != nil {
		printNotice(os.Stderr, "mini: refresh token for %s failed — run: mini auth %s\n", p.server.Name, p.server.Name)
		return nil, err
	}
	p.login.Token = refreshed
	if saveErr := auth.SaveLogin(p.configDir, p.server.Name, p.login); saveErr != nil {
		printNotice(os.Stderr, "mini: save refreshed login for %s: %v\n", p.server.Name, saveErr)
	}
	return refreshed, nil
}

var openBrowser = auth.Browser.Open

func signInAt(authURL string) string {
	if site := auth.SignInSite(authURL); site != "" {
		return " at " + site
	}
	return ""
}
