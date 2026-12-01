package main

import (
	"bytes"
	"context"
	"errors"
	"log"
	"path/filepath"
	"strings"
	"sync"

	"github.com/getfusi/mini/cmd/mini/initcmd/tui"
	"github.com/getfusi/mini/internal/auth"
)

type initLoginStart func(ctx context.Context, configDir, name string) (tui.Login, error)

// pagesToOpen collects the servers whose login ended on the bare sign-in page, which init opens once it saves.
type pagesToOpen struct {
	mu    sync.Mutex
	names []string
}

func (p *pagesToOpen) add(name string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.names = append(p.names, name)
}

func (p *pagesToOpen) list() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.names...)
}

func initLoginStarter(rootConfigDir string, pages *pagesToOpen) initLoginStart {
	return func(ctx context.Context, configDir, name string) (tui.Login, error) {
		cfg, sc, err := loadOAuthServerAndConfig(
			ctx, oauthServerLookup{configDir: configDir, name: name, warnings: log.Writer()},
		)
		if err != nil {
			return tui.Login{}, err
		}
		params := pkceFlowParamsFor(configDir, cfg, sc)
		// A server this run adds saves its login to the stage, which the daemon must not see before init saves.
		if filepath.Clean(configDir) == filepath.Clean(rootConfigDir) {
			params.locateDaemon = daemonLocatorFor(configDir)
		}
		login, err := startBrowserLogin(ctx, params)
		if err != nil {
			return tui.Login{}, err
		}
		wait := func() error {
			err := waitForInitLogin(name, login)
			if err == nil && !login.viaDaemon {
				pages.add(name)
			}
			return err
		}
		return tui.Login{URL: login.url, Wait: wait}, nil
	}
}

// waitForInitLogin logs instead of printing, since init's screen owns the terminal.
func waitForInitLogin(name string, login browserLogin) error {
	result, err := login.wait()
	if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
		log.Printf("login to %s failed: %s", name, auth.ExplainLogin(name, err))
	}
	if err == nil && result.connectErr != "" {
		var connectLog bytes.Buffer
		printConnectFailure(&connectLog, name, result)
		log.Printf("authorized %s; %s", name, strings.TrimSuffix(connectLog.String(), "\n"))
	}
	return err
}
