package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/daemon"
	"github.com/getfusi/mini/internal/version"
)

func newDaemonCmd(opts *rootOptions) *cobra.Command {
	var logLevel string
	cmd := &cobra.Command{
		Use:   "daemon",
		Short: "Run mini in the background for your agents; they start it for you",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runDaemon(opts.configDir, logLevel)
		},
	}
	cmd.Flags().StringVar(&logLevel, "log-level", "", "log level (debug|info|warn|error)")
	cmd.AddCommand(newDaemonStatusCmd(opts), newDaemonStopCmd(opts), newDaemonRestartCmd(opts))
	return cmd
}

func newDaemonStatusCmd(opts *rootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show whether mini is running in the background",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runDaemonStatus(opts.configDir)
		},
	}
}

func runDaemon(configDir string, logLevel string) error {
	rc, err := loadDaemonConfig(configDir)
	if err != nil {
		return err
	}
	logW := daemon.OpenCappedLog(daemon.LogPath(configDir))
	defer logW.Close() //nolint:errcheck // Capped log writes are direct diagnostics; daemon shutdown does not promise durable logs.
	warnSettings(logW, rc.SettingsErr)
	logger := buildLogger(rc.Cfg, logLevel, logW)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	servers, err := fillEnvFromShellProfile(
		ctx,
		shellEnvParams{ConfigDir: configDir, Servers: rc.Servers, Logger: logger},
	)
	if err != nil {
		return err
	}
	ln, err := bindSocket(socketBindParams{Socket: daemon.SocketPath(configDir), Chmod: os.Chmod})
	if err != nil || ln == nil {
		return err
	}
	return serveDaemon(ctx, DaemonServeParams{
		ConfigDir: configDir, Cfg: rc.Cfg, Servers: servers.Loaded, Logger: logger, Listener: ln,
		SettingsErr: rc.SettingsErr,
	})
}

func loadDaemonConfig(configDir string) (runConfig, error) {
	if err := daemon.CheckSocketPath(configDir); err != nil {
		return runConfig{}, err
	}
	rc, err := loadRunConfig(configDir)
	if err != nil {
		return runConfig{}, err
	}
	if err := ensureDaemonNotRunning(configDir); err != nil {
		return runConfig{}, err
	}
	return rc, nil
}

type DaemonServeParams struct {
	ConfigDir   string
	Cfg         *config.Config
	Servers     []config.ServerConfig
	Logger      *slog.Logger
	Listener    net.Listener
	SettingsErr error
}

func serveDaemon(ctx context.Context, p DaemonServeParams) error {
	token, err := mintDaemonToken(p.ConfigDir)
	if err != nil {
		if closeErr := p.Listener.Close(); closeErr != nil {
			return errors.Join(err, fmt.Errorf("close daemon socket listener: %w", closeErr))
		}
		return err
	}
	srv := buildAndStart(ctx, BuildServerParams{
		Cfg: p.Cfg, ConfigDir: p.ConfigDir, Logger: p.Logger, Servers: p.Servers,
		DaemonAuthToken: token, ServeConfigPage: true, SettingsErr: p.SettingsErr,
	})
	defer srv.Close()
	return startDaemonHTTP(ctx, DaemonHTTPParams{Srv: srv, Listener: p.Listener})
}

func mintDaemonToken(configDir string) (string, error) {
	token, err := daemon.EnsureToken(configDir)
	if err != nil {
		return "", fmt.Errorf("write daemon token: %w", err)
	}
	return token, nil
}

func ensureDaemonNotRunning(configDir string) error {
	if daemon.Running(configDir) {
		return fmt.Errorf("daemon already running (socket: %s)", daemon.SocketPath(configDir))
	}
	return nil
}

type DaemonHTTPParams struct {
	Srv      daemonHTTPService
	Listener net.Listener
}

func runDaemonStatus(configDir string) error {
	h, err := daemon.ReadHealth(configDir)
	var unhealthy *daemon.UnhealthyError
	switch {
	case errors.Is(err, daemon.ErrNotRunning):
		fmt.Println("daemon: not running")
		return nil
	case errors.As(err, &unhealthy):
		fmt.Printf("daemon: unhealthy (HTTP %d); run `mini daemon restart`\n", unhealthy.StatusCode)
		return nil
	case err != nil:
		return err
	}
	fmt.Printf(
		"daemon: running %s%s, %s\n",
		runningVersion(h.Version),
		socketOwner(configDir),
		agentSessions(h.Sessions),
	)
	if h.Version != version.Version && !daemon.IsNewerRelease(h.Version, version.Version) {
		fmt.Printf("this mini is %s; run `mini daemon restart` to switch your agents to it\n", version.Version)
	}
	return nil
}

func runningVersion(v string) string {
	if v == "" {
		return "an older version"
	}
	return v
}

func socketOwner(configDir string) string {
	pid, err := daemon.SocketOwnerPID(configDir)
	if err != nil {
		return ""
	}
	return fmt.Sprintf(" (pid %d)", pid)
}

func agentSessions(n int) string {
	if n == 1 {
		return "1 agent session"
	}
	return fmt.Sprintf("%d agent sessions", n)
}
