package main

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/getfusi/mini/cmd/mini/initcmd/tui"
	"github.com/getfusi/mini/internal/config"
)

var errInitQuit = errors.New("init quit; no servers were added and no agent was changed")

func runFullScreenInit(configDir string) error {
	setup, err := setupFromFlags(configDir, initFlags{importAll: true})
	if err != nil {
		return err
	}
	logs := newLogFile(configDir, "init.log")
	restore := logs.redirect()
	pages := &pagesToOpen{}
	out, runErr := tui.Run(tui.Params{
		Setup:       setup,
		LoadCatalog: publishedCatalogSource().load,
		StartLogin:  initLoginStarter(configDir, pages),
	})
	restore()
	err = reportFullScreenInit(configDir, out, runErr)
	if path, ok := logs.written(); ok {
		fmt.Fprintf(os.Stderr, "mini: messages logged during setup are in %s\n", path)
	}
	if out.Saved {
		openSignedInPages(
			openPagesParams{configDir: configDir, names: pages.list(), out: os.Stdout, open: runConfigPage},
		)
	}
	return err
}

func reportFullScreenInit(configDir string, out tui.Outcome, runErr error) error {
	if !out.Saved {
		if runErr != nil {
			return runErr
		}
		return &exitError{code: 1, err: errInitQuit}
	}
	reportErr := printReport(out.Report)
	if err := createConfigDirs(configDir); err != nil {
		return fmt.Errorf("create config dirs: %w", err)
	}
	return reportErr
}

type openPagesParams struct {
	configDir string
	names     []string
	out       io.Writer
	open      func(configDir, name string, out io.Writer) error
}

// openSignedInPages skips a server init signed into but couldn't save; the report already says why.
func openSignedInPages(p openPagesParams) {
	for _, name := range p.names {
		if _, found, err := config.LookupServer(p.configDir, name); err != nil || !found {
			continue
		}
		if err := p.open(p.configDir, name, p.out); err != nil {
			printNotice(
				p.out,
				"note: couldn't open %s's page: %v\nRun `mini config %s` to see its tools.\n",
				name,
				err,
				name,
			)
		}
	}
}
