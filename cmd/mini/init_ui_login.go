package main

import (
	"bytes"
	"context"
	"errors"
	"log"
	"path/filepath"
	"strings"

	"github.com/getfusi/mini/cmd/mini/initcmd/tui"
	"github.com/getfusi/mini/internal/auth"
)

type initLoginStart func(ctx context.Context, configDir, name string) (tui.Login, error)

func initLoginStarter(rootConfigDir string) initLoginStart {
	return func(ctx context.Context, configDir, name string) (tui.Login, error) {
		cfg, sc, err := loadOAuthServerAndConfig(
			ctx, oauthServerLookup{configDir: configDir, name: name, warnings: log.Writer()},
		)
		if err != nil {
			return tui.Login{}, err
		}
		params := pkceFlowParamsFor(configDir, cfg, sc)
		// A server that couldn't move into mini logs in to the stage, which the daemon must not see before init saves.
		if filepath.Clean(configDir) == filepath.Clean(rootConfigDir) {
			params.locateDaemon = daemonLocatorFor(configDir)
		}
		login, err := startBrowserLogin(ctx, params)
		if err != nil {
			return tui.Login{}, err
		}
		params.opener(login.url) //nolint:errcheck // init shows the URL, so a failed open only costs a click
		return tui.Login{URL: login.url, Wait: func() error { return waitForInitLogin(name, login) }}, nil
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
		log.Printf("logged in to %s; %s", name, strings.TrimSuffix(connectLog.String(), "\n"))
	}
	return err
}
