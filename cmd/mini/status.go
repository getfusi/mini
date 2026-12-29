package main

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/getfusi/mini/internal/auth/provider"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/invoke"
	"github.com/getfusi/mini/internal/transport"
)

const noServersConfigured = "no servers yet; run `mini init` to pick some from the catalog, or `mini add NAME --url URL`"

const unknownTransport = "-"

func newLsCmd(opts *rootOptions) *cobra.Command {
	var noDaemon bool
	cmd := &cobra.Command{
		Use:     "ls [SERVER] [TOOL]",
		Aliases: []string{"list"},
		Short:   "List servers, a server's tools, or one tool's details",
		Long:    "List configured servers and check their connections. With SERVER, list its tools and the hints each gives about what it does. With SERVER and TOOL, show the description and arguments.",
		Example: "  mini ls\n  mini ls notion\n  mini ls notion notion-search",
		Args:    usageArgs(cobra.MaximumNArgs(2)),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runList(listParams{
				ConfigDir: opts.configDir, Out: cmd.OutOrStdout(), NoDaemon: noDaemon,
			}, args)
		},
	}
	cmd.Flags().BoolVar(&noDaemon, "no-daemon", false, noDaemonHelp)
	return cmd
}

func newStatusCmd(opts *rootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Check each server's connection",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runStatus(opts.configDir, cmd.OutOrStdout())
		},
	}
}

func runList(p listParams, args []string) error {
	if len(args) == 0 {
		if p.NoDaemon {
			return usageErrf("--no-daemon requires a server name")
		}
		return listAllServers(p.ConfigDir, p.Out)
	}
	p.ServerName = args[0]
	if len(args) == 1 {
		return listServerTools(p)
	}
	p.ToolName = args[1]
	return listToolDetail(p)
}

func noServers(servers config.Servers) bool {
	return len(servers.Loaded) == 0 && len(servers.Broken) == 0
}

func serverTransport(sc config.ServerConfig) string {
	if sc.Transport == "" {
		return "stdio"
	}
	return string(sc.Transport)
}

func serverTarget(sc config.ServerConfig) string {
	if sc.URL != "" {
		return transport.DisplayURL(sc.URL)
	}
	return sc.Command
}

func runStatus(configDir string, out io.Writer) error {
	rc, err := loadRunConfig(configDir)
	if err != nil {
		return err
	}
	if noServers(rc.Servers) {
		warnSettings(os.Stderr, rc.SettingsErr)
		_, writeErr := fmt.Fprintln(out, noServersConfigured)
		return writeErr
	}
	anyFailed, err := printStatus(configDir, rc, out)
	if err != nil {
		return err
	}
	if anyFailed {
		return fmt.Errorf("one or more servers are unhealthy")
	}
	return nil
}

func printStatus(configDir string, rc runConfig, out io.Writer) (bool, error) {
	report, fetchErr := fetchDaemonStatus(configDir)
	// The running mini keeps the environment it started with, so its view can differ from this terminal's.
	if fetchErr == nil {
		return printDaemonStatus(daemonStatusParams{Out: out, Warn: os.Stderr, Servers: rc.Servers, Report: report})
	}
	warnSettings(os.Stderr, rc.SettingsErr)
	anyFailed, err := printTerminalStatus(out, rc.Servers, func(ctx context.Context) probeFunc {
		return probeWith(rc.Cfg, configDir, newProviderRegistry(ctx))
	})
	if err == nil {
		_, err = fmt.Fprintln(out, terminalNoteFor(fetchErr))
	}
	return anyFailed, err
}

func printTerminalStatus(
	out io.Writer,
	servers config.Servers,
	newProbe func(context.Context) probeFunc,
) (bool, error) {
	// No time limit here: it would end a server's check before the handshake_timeout its owner set.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	return printStatusTable(statusTableParams{Context: ctx, Probe: newProbe(ctx), Out: out, Servers: servers})
}

type probeFunc func(context.Context, config.ServerConfig) (int, error)

func probeWith(cfg *config.Config, configDir string, providers *provider.Registry) probeFunc {
	return func(ctx context.Context, sc config.ServerConfig) (int, error) {
		tools, err := invoke.Probe(ctx, invoke.ProbeParams{
			Config: cfg, ConfigDir: configDir, Server: sc, ProviderRegistry: providers,
		})
		remedy := invoke.LoginRemedy(
			invoke.LoginRemedyParams{ConfigDir: configDir, Server: sc, CommandEndedBy: context.Cause(ctx)},
			err,
		)
		return tools, cmp.Or(remedy, err)
	}
}

type statusTableParams struct {
	Context context.Context
	Probe   probeFunc
	Out     io.Writer
	Servers config.Servers
}

func printStatusTable(p statusTableParams) (bool, error) {
	w, err := startStatusTable(p.Out, p.Servers.Broken)
	if err != nil {
		return false, err
	}
	anyFailed := len(p.Servers.Broken) > 0
	rows := probeConcurrently(p.Servers.Loaded, func(sc config.ServerConfig) statusRow {
		return withProjectionsProblem(probeStatus(p.Context, p.Probe, sc))
	})
	for _, row := range rows {
		if err := printStatusRow(w, row); err != nil {
			return anyFailed, err
		}
		anyFailed = row.failed || anyFailed
	}
	if err := w.Flush(); err != nil {
		return anyFailed, fmt.Errorf("flush status table: %w", err)
	}
	return anyFailed, nil
}

func startStatusTable(out io.Writer, broken []config.SourceError) (*tabwriter.Writer, error) {
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	if _, err := fmt.Fprintln(w, "NAME\tTRANSPORT\tSTATUS\tTOOLS"); err != nil {
		return nil, fmt.Errorf("write status table header: %w", err)
	}
	return w, printBrokenServerRows(w, broken)
}

func printBrokenServerRows(w io.Writer, broken []config.SourceError) error {
	for _, se := range broken {
		if _, err := fmt.Fprintf(
			w,
			"%s\t%s\terror: %s\t-\n",
			se.ServerName,
			unknownTransport,
			invoke.SingleLine(se.Err),
		); err != nil {
			return fmt.Errorf("write broken server row: %w", err)
		}
	}
	return nil
}

type statusRow struct {
	config config.ServerConfig
	status string
	tools  string
	failed bool
}

func withProjectionsProblem(row statusRow) statusRow {
	if row.config.ProjectionsErr == nil {
		return row
	}
	warning := "warning: " + projectionsRemedy(*row.config.ProjectionsErr)
	if row.status != "ok" {
		warning = row.status + "; " + warning
	}
	row.status, row.failed = warning, true
	return row
}

func projectionsRemedy(se config.SourceError) string {
	fix := "them"
	if se.Rule != "" {
		fix = "the " + se.Rule + " rule"
	}
	place := "in"
	if se.Line > 0 {
		place = fmt.Sprintf("on line %d of", se.Line)
	}
	return invoke.SingleLine(fmt.Errorf("trimming rules have a mistake; fix %s %s %s: %w",
		fix, place, filepath.Base(se.Path), se.Reason))
}

func probeStatus(ctx context.Context, probe probeFunc, sc config.ServerConfig) statusRow {
	row := statusRow{config: sc, status: "disabled", tools: "-"}
	if !sc.IsEnabled() {
		return row
	}
	tools, err := probe(ctx, sc)
	if err != nil {
		row.status, row.failed = "error: "+invoke.SingleLine(err), true
		return row
	}
	row.status = "ok"
	row.tools = strconv.Itoa(tools)
	return row
}

func printStatusRow(w io.Writer, row statusRow) error {
	_, err := fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", row.config.Name, serverTransport(row.config), row.status, row.tools)
	if err != nil {
		return fmt.Errorf("write status row: %w", err)
	}
	return nil
}
