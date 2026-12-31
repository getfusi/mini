package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"time"

	"golang.org/x/oauth2"

	"github.com/getfusi/mini/internal/auth"
	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/daemon"
	"github.com/getfusi/mini/internal/transport"
)

type pkceFlowParams struct {
	configDir    string
	serverName   string
	opener       func(string) error
	sc           *config.ServerConfig
	locateDaemon daemonLocator
}

func pkceFlowParamsFor(configDir string, cfg *config.Config, sc *config.ServerConfig) pkceFlowParams {
	return pkceFlowParams{configDir: configDir, serverName: sc.Name, opener: loginOpener(cfg, *sc, configDir), sc: sc}
}

func doPKCEFlow(p pkceFlowParams) (loginResult, error) {
	printNotice(os.Stdout, "Logging in to %s...\n", p.serverName)
	login, err := startBrowserLogin(context.Background(), p)
	if err != nil {
		return loginResult{}, err
	}
	printNotice(os.Stdout, "Opening your browser to log in%s%s. If it didn't open, go to:\n%s\n\n",
		agentAddedAddress(*p.sc), signInAt(login.url), login.url)
	p.opener(login.url) //nolint:errcheck // the URL is printed, so a failed open only costs a click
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
		return nil, fmt.Errorf("login: %w", err)
	}
	if err := auth.SaveLogin(p.configDir, p.serverName, saved); err != nil {
		return nil, fmt.Errorf("save login: %w", err)
	}
	return saved.Token, nil
}

func loginOpener(cfg *config.Config, sc config.ServerConfig, configDir string) func(string) error {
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

var openBrowser = auth.Browser.Open

func agentAddedAddress(sc config.ServerConfig) string {
	if !sc.AgentAdded {
		return ""
	}
	return " to " + transport.DisplayURL(sc.URL)
}

func signInAt(authURL string) string {
	if site := auth.SignInSite(authURL); site != "" {
		return " at " + site
	}
	return ""
}

var errUseLocalLogin = errors.New("no daemon login")

var errLoginInterrupted = errors.New("login interrupted")

var daemonLocatorFor = locateDaemonIn

type daemonLocator func() (socket, token string, err error)

// Starts mini when none runs, as `mini config` does, so the browser lands on the server's tools after the login.
func locateDaemonIn(configDir string) daemonLocator {
	return func() (string, string, error) {
		if err := daemon.CheckSocketPath(configDir); err != nil {
			return "", "", err
		}
		if err := ensureDaemonRunning(configDir, slog.New(slog.DiscardHandler)); err != nil {
			return "", "", errUseLocalLogin
		}
		token, err := daemon.ReadToken(configDir)
		return daemon.SocketPath(configDir), token, err
	}
}

func startDaemonLogin(ctx context.Context, p pkceFlowParams) (browserLogin, error) {
	socket, token, err := p.locateDaemon()
	if err != nil {
		return browserLogin{}, errUseLocalLogin
	}
	ctx, cancel := context.WithTimeout(ctx, auth.LoginTimeout)
	stream, err := openDaemonLogin(ctx, daemonLoginRequest{socket: socket, token: token, server: p.serverName})
	if err != nil {
		cancel()
		return browserLogin{}, err
	}
	url, err := stream.readURL()
	if err != nil {
		stream.close()
		cancel()
		return browserLogin{}, err
	}
	wait := func() (loginResult, error) {
		defer cancel()
		defer stream.close()
		return stream.readOutcome()
	}
	return browserLogin{url: url, wait: wait}, nil
}

type daemonLoginRequest struct {
	socket, token, server string
}

func openDaemonLogin(ctx context.Context, r daemonLoginRequest) (*daemonLoginStream, error) {
	body, err := json.Marshal(daemon.LoginRequest{Server: r.server})
	if err != nil {
		return nil, err
	}
	loginURL := "http://localhost" + daemon.LoginPath
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, loginURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+r.token)
	req.Header.Set("Content-Type", "application/json")
	// No client timeout: ctx bounds the whole login, browser step included.
	resp, err := daemon.SocketClient(r.socket, 0).Do(req) //nolint:bodyclose // the returned stream owns and closes it
	if err != nil {
		return nil, loginInterrupted(ctx)
	}
	stream := &daemonLoginStream{ctx: ctx, body: resp.Body, lines: json.NewDecoder(resp.Body)}
	if err := loginRefused(resp.StatusCode, stream); err != nil {
		stream.close()
		return nil, err
	}
	return stream, nil
}

func loginRefused(status int, stream *daemonLoginStream) error {
	if status == http.StatusOK {
		return nil
	}
	var line daemon.LoginLine
	if err := stream.lines.Decode(&line); err != nil || line.Message == "" {
		return fmt.Errorf("login failed (HTTP %d)", status)
	}
	return errors.New(line.Message)
}

type daemonLoginStream struct {
	ctx   context.Context
	body  io.ReadCloser
	lines *json.Decoder
}

func (s *daemonLoginStream) close() {
	s.body.Close() //nolint:errcheck // the stream is fully read or abandoned; Close only releases the connection
}

func (s *daemonLoginStream) readURL() (string, error) {
	var line daemon.LoginLine
	if err := s.lines.Decode(&line); err != nil || line.URL == "" {
		return "", loginInterrupted(s.ctx)
	}
	return line.URL, nil
}

func (s *daemonLoginStream) readOutcome() (loginResult, error) {
	var line daemon.LoginLine
	if err := s.lines.Decode(&line); err != nil {
		return loginResult{}, loginInterrupted(s.ctx)
	}
	if line.Error != "" {
		return loginResult{}, errors.New(cmp.Or(line.Message, line.Error))
	}
	if !line.OK {
		return loginResult{}, loginInterrupted(s.ctx)
	}
	return loginResultFrom(line), nil
}

func loginResultFrom(line daemon.LoginLine) loginResult {
	var result loginResult
	if line.Expires != "" {
		//nolint:errcheck // an unparsable expiry reads as none, which is what the terminal then prints
		result.expiry, _ = time.Parse(time.RFC3339, line.Expires)
	}
	result.connectErr = line.ConnectError
	result.connectRetrying = line.ConnectRetrying
	return result
}

func loginInterrupted(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("%w: %w", errLoginInterrupted, err)
	}
	return errLoginInterrupted
}
