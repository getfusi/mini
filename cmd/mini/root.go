package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"

	"github.com/spf13/cobra"

	"github.com/getfusi/mini/internal/auth/provider"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/version"
)

func main() {
	root := newRootCmd()
	if err := root.Execute(); err != nil {
		printNotice(os.Stderr, "mini: %v\n", err)
		os.Exit(exitCodeFor(err))
	}
}

type rootOptions struct {
	configDir        string
	defaultConfigErr error
}

func newRootCmd() *cobra.Command {
	opts := rootOptionsForDefaults()
	root := &cobra.Command{
		Use:   "mini [--config DIR]",
		Short: "mini sits between your agents and the servers they use",
		Long: "mini sits between your AI agents and the MCP servers they use, like GitHub, Linear and Slack.\n" +
			"You choose what each tool sends back and which tools your agents see.\n\n" +
			"New here? Run `mini init` to bring in the servers your agents already use and pick more from the catalog.",
		Version: version.Version,
	}
	configureRootCmd(root, opts)
	return root
}

func rootOptionsForDefaults() *rootOptions {
	dir, err := config.DefaultConfigDir()
	return &rootOptions{configDir: dir, defaultConfigErr: err}
}

func configureRootCmd(root *cobra.Command, opts *rootOptions) {
	root.SetVersionTemplate("{{.Version}}\n")
	root.SilenceUsage = true
	root.SilenceErrors = true
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error { return usageErrf("%v", err) })
	root.PersistentFlags().StringVar(&opts.configDir, "config", opts.configDir, "use the config directory `DIR`")
	root.PersistentPreRunE = func(cmd *cobra.Command, _ []string) error {
		if opts.defaultConfigErr == nil || opts.configDir != "" || configFreeCommand(cmd) {
			return nil
		}
		return fmt.Errorf("cannot determine default config directory; pass --config DIR: %w", opts.defaultConfigErr)
	}
	root.AddCommand(subcommands(opts)...)
	logToFileWhileRunning(root, opts)
}

func logToFileWhileRunning(cmd *cobra.Command, opts *rootOptions) {
	for _, sub := range cmd.Commands() {
		logToFileWhileRunning(sub, opts)
	}
	run := cmd.RunE
	if run == nil {
		return
	}
	cmd.RunE = func(c *cobra.Command, args []string) error {
		if opts.configDir != "" {
			defer newLogFile(opts.configDir, "cli.log", slog.LevelInfo).redirect()()
		}
		return run(c, args)
	}
}

// newProviderRegistry is closed when ctx ends: a token refresh runs on the registry's lifetime, not the
// caller's ctx, so closing the registry is what stops a cancelled command from waiting on one.
func newProviderRegistry(ctx context.Context) *provider.Registry {
	providers := provider.NewRegistryReportingPersistFailures(func(serverName string, err error) {
		printNotice(
			os.Stderr,
			"mini: renewed the login for %s but couldn't save it: %v. The next command may ask you to log in again.\n",
			serverName,
			err,
		)
	})
	context.AfterFunc(ctx, providers.Close)
	return providers
}

func configFreeCommand(cmd *cobra.Command) bool {
	return cmd.Name() == "help" || cmd.Name() == "version" || cmd.Flags().Changed("version")
}

func subcommands(opts *rootOptions) []*cobra.Command {
	return []*cobra.Command{
		newConnectCmd(opts),
		newDaemonCmd(opts),
		newLsCmd(opts),
		newAddCmd(opts),
		newRmCmd(opts),
		newStatusCmd(opts),
		newCleanupCmd(opts),
		newLoginCmd(opts),
		newConfigCmd(opts),
		newTestCmd(opts),
		newInitCmd(opts),
		newCallCmd(opts),
		newVersionCmd(),
	}
}

func usageArgs(validate cobra.PositionalArgs) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if err := validate(cmd, args); err != nil {
			return usageErrf("%v", err)
		}
		return nil
	}
}

func newVersionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print mini's version",
		RunE: func(cmd *cobra.Command, args []string) error {
			fmt.Println(version.Version)
			return nil
		},
	}
}
