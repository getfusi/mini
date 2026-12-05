package main

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"

	"github.com/getfusi/mini/cmd/mini/initcmd/tui"
)

var errInitQuit = errors.New("init quit; no servers were added and no agent was changed")

func quitError(kept []string) error {
	if len(kept) == 0 {
		return errInitQuit
	}
	return fmt.Errorf("init quit; kept %s, which you signed in to, but added no other servers and changed no agent",
		strings.Join(kept, ", "))
}

func runFullScreenInit(configDir string) error {
	setup, err := setupFromFlags(configDir, initFlags{importAll: true})
	if err != nil {
		return err
	}
	// Only warnings: a pointer to the file after a setup that went fine would send the user looking for a problem.
	logs := newLogFile(configDir, "init.log", slog.LevelWarn)
	restore := logs.redirect()
	out, runErr := tui.Run(tui.Params{
		Setup:       setup,
		LoadCatalog: publishedCatalogSource().load,
		StartLogin:  initLoginStarter(configDir),
	})
	restore()
	err = reportFullScreenInit(configDir, out, runErr)
	if path, ok := logs.written(); ok {
		fmt.Fprintf(os.Stderr, "mini: warnings from setup are in %s\n", path)
	}
	return err
}

func reportFullScreenInit(configDir string, out tui.Outcome, runErr error) error {
	if !out.Saved {
		if runErr != nil && len(out.Kept) > 0 {
			return fmt.Errorf("%w; mini kept %s, which you signed in to", runErr, strings.Join(out.Kept, ", "))
		}
		if runErr != nil {
			return runErr
		}
		return &exitError{code: 1, err: quitError(out.Kept)}
	}
	reportErr := printReport(out.Report)
	if err := createConfigDirs(configDir); err != nil {
		return fmt.Errorf("create config dirs: %w", err)
	}
	return reportErr
}
