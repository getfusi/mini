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

	"github.com/spf13/cobra"

	"github.com/getfusi/mini/internal/auth"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/invoke"
	"github.com/getfusi/mini/internal/ops"
	"github.com/getfusi/mini/internal/transport"
)

func newLoginCmd(opts *rootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "login NAME",
		Short: "Log in to a server in your browser",
		Args:  usageArgs(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			runLogin(opts.configDir, args[0])
			return nil
		},
	}
}

func runLogin(configDir, serverName string) {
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
		return nil, nil, fmt.Errorf("%s doesn't sign in through a browser, so there's nothing for mini login to do; "+
			"if it needs a token, set it in %s", l.name, config.ServerPath(l.configDir, l.name))
	}
	return cfg, sc, nil
}

// discoverOAuth finds out whether a server mini hasn't connected to yet signs in through a browser, as
// `mini status` would, so `mini login` works right after `mini add --no-connect` or a hand-written file.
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
	printLoginResult(p.out, p.sc.Name, result.expiry)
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

func printLoginResult(out io.Writer, name string, expiry time.Time) {
	if expiry.IsZero() {
		printNotice(out, "logged in to %s (no expiry)\n", name)
	} else {
		printNotice(out, "logged in to %s (expires %s)\n", name, expiry.Format(time.RFC3339))
	}
}
