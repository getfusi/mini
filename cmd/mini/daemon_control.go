package main

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/daemon"
	"github.com/getfusi/mini/internal/version"
)

func newDaemonStopCmd(opts *rootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "stop",
		Short: "Stop the running mini; agents start it again when they next need it",
		Args:  usageArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !daemon.Running(opts.configDir) {
				_, err := fmt.Fprintln(cmd.OutOrStdout(), "mini isn't running")
				return err
			}
			if err := daemon.Stop(opts.configDir, daemonStopTimeout, clock.System()); err != nil {
				return err
			}
			_, err := fmt.Fprintln(cmd.OutOrStdout(), "stopped mini")
			return err
		},
	}
}

func newDaemonRestartCmd(opts *rootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "restart",
		Short: "Restart mini with this version and your current environment, keeping agents connected",
		Args:  usageArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := daemon.Restart(opts.configDir, daemonLifecycle()); err != nil {
				return fmt.Errorf("restart mini: %w", err)
			}
			_, err := fmt.Fprintf(cmd.OutOrStdout(), "restarted mini %s\n", version.Version)
			return err
		},
	}
}
