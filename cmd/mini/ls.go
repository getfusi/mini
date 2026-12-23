package main

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"slices"
	"sort"
	"strings"
	"text/tabwriter"

	"github.com/getfusi/mini/internal/termtext"

	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/invoke"
	"github.com/getfusi/mini/internal/transport"
)

func listServerTools(p listParams) error {
	configDir, serverName, out := p.ConfigDir, p.ServerName, p.Out
	listed, cleanup, err := fetchTools(p)
	if err != nil {
		return err
	}
	defer cleanup()
	if err = printServerTools(out, serverName, listed.enabled); err != nil {
		return err
	}
	return printDisabledCount(out, listed, config.ServerPath(configDir, serverName))
}

func printServerTools(out io.Writer, serverName string, tools []transport.ToolDefinition) error {
	if len(tools) == 0 {
		_, err := fmt.Fprintln(out, "No tools available.")
		return err
	}
	if err := printToolTable(out, tools); err != nil {
		return err
	}
	_, err := fmt.Fprintf(out, "\nDetails: mini ls %s <tool>\n", serverName)
	return err
}

func printDisabledCount(out io.Writer, listed listedTools, serverFile string) error {
	if listed.disabled == 0 {
		return nil
	}
	noun := "tools"
	if listed.disabled == 1 {
		noun = "tool"
	}
	_, err := fmt.Fprintf(out, "%d %s disabled for agents (permissions in %s)\n", listed.disabled, noun, serverFile)
	return err
}

type listParams struct {
	ConfigDir  string
	ServerName string
	ToolName   string
	Out        io.Writer
	NoDaemon   bool
}

func listToolDetail(p listParams) error {
	listed, cleanup, err := fetchTools(p)
	if err != nil {
		return err
	}
	defer cleanup()
	for _, t := range listed.enabled {
		if t.Name == p.ToolName {
			return printToolDetail(p.Out, t)
		}
	}
	return fmt.Errorf("tool %q not found on server %q", p.ToolName, p.ServerName)
}

type listedTools struct {
	enabled  []transport.ToolDefinition
	disabled int
}

func fetchTools(p listParams) (listedTools, func(), error) {
	configDir, serverName := p.ConfigDir, p.ServerName
	cfg, sc, err := loadOneServer(configDir, serverName, os.Stderr)
	if err != nil {
		return listedTools{}, nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	conn, toolList, err := openCommandConnection(
		ctx,
		daemonConnectParams{noDaemon: p.NoDaemon, DialParams: invoke.DialParams{
			Config: cfg, Server: *sc, ConfigDir: configDir, ProviderRegistry: newProviderRegistry(ctx),
			Logger: textLogger(os.Stderr, slog.LevelError), Clock: clock.System(),
		}},
	)
	if err != nil {
		cancel()
		return listedTools{}, nil, cmp.Or(
			invoke.LoginRemedy(invoke.LoginRemedyParams{ConfigDir: configDir, Server: *sc}, err),
			err,
		)
	}
	cleanup := func() {
		cancel()
		conn.Close() //nolint:errcheck // The tools are the answer; closing a killed stdio process may report its exit status.
	}
	return enabledTools(toolList.Tools, sc.Permissions), cleanup, nil
}

func enabledTools(tools []transport.ToolDefinition, perms *config.PermissionsConfig) listedTools {
	all := len(tools)
	enabled := slices.DeleteFunc(tools, func(t transport.ToolDefinition) bool { return !perms.Enables(t.Name) })
	return listedTools{enabled: enabled, disabled: all - len(enabled)}
}

func printToolTable(out io.Writer, tools []transport.ToolDefinition) error {
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	if _, err := fmt.Fprintln(w, "TOOL\tHINTS"); err != nil {
		return fmt.Errorf("write tool table header: %w", err)
	}
	for _, t := range tools {
		if _, err := fmt.Fprintf(w, "%s\t%s\n", termtext.Line(t.Name), toolHints(t.Annotations)); err != nil {
			return fmt.Errorf("write tool table row: %w", err)
		}
	}
	if err := w.Flush(); err != nil {
		return fmt.Errorf("flush tool table: %w", err)
	}
	return nil
}

func printToolDetail(out io.Writer, t transport.ToolDefinition) error {
	if _, err := fmt.Fprintln(out, termtext.Line(t.Name)); err != nil {
		return fmt.Errorf("write tool name: %w", err)
	}
	if t.Description != "" {
		if _, err := fmt.Fprintln(
			out,
			"  "+strings.ReplaceAll(termtext.Safe(t.Description), "\n", "\n  "),
		); err != nil {
			return fmt.Errorf("write tool description: %w", err)
		}
	}
	args := parseArgDefs(t.InputSchema)
	if len(args) == 0 {
		return nil
	}
	if _, err := fmt.Fprintln(out); err != nil {
		return fmt.Errorf("write tool detail separator: %w", err)
	}
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	for _, a := range args {
		req := "optional"
		if a.Required {
			req = "required"
		}
		if _, err := fmt.Fprintf(w, "  %s\t%s\t%s\t%s\n", termtext.Line(a.Name), termtext.Line(a.Type), req,
			termtext.Line(a.Description)); err != nil {
			return fmt.Errorf("write tool argument row: %w", err)
		}
	}
	if err := w.Flush(); err != nil {
		return fmt.Errorf("flush tool detail: %w", err)
	}
	return nil
}

type argDef struct {
	Name        string
	Type        string
	Description string
	Required    bool
}

type rawInputSchema struct {
	Properties map[string]struct {
		Type        string `json:"type"`
		Description string `json:"description"`
	} `json:"properties"`
	Required []string `json:"required"`
}

func parseArgDefs(schema json.RawMessage) []argDef {
	if len(schema) == 0 {
		return nil
	}
	var s rawInputSchema
	if err := json.Unmarshal(schema, &s); err != nil {
		return nil
	}
	return buildArgDefs(s)
}

func buildArgDefs(s rawInputSchema) []argDef {
	req := requiredSet(s.Required)
	args := make([]argDef, 0, len(s.Properties))
	for name, prop := range s.Properties {
		t := prop.Type
		if t == "" {
			t = "any"
		}
		args = append(args, argDef{Name: name, Type: t, Description: prop.Description, Required: req[name]})
	}
	sort.Slice(args, func(i, j int) bool {
		if args[i].Required != args[j].Required {
			return args[i].Required
		}
		return args[i].Name < args[j].Name
	})
	return args
}

func requiredSet(names []string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	return m
}
