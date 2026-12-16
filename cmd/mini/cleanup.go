package main

import (
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/response"
)

func newCleanupCmd(opts *rootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "cleanup",
		Short: "Delete stored results that have expired",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runCleanup(opts.configDir, cmd.OutOrStdout(), clock.System())
		},
	}
}

func runCleanup(configDir string, out io.Writer, clock clock.Clock) error {
	cfg, err := config.LoadMain(configDir)
	if err != nil {
		return fmt.Errorf("cleanup: %w", err)
	}
	removed, freed, err := response.RemoveExpired(response.StoreConfigFrom(cfg, configDir), clock.Now())
	if err != nil {
		return fmt.Errorf("cleanup: %w", err)
	}
	if removed == 0 {
		printNotice(out, "nothing to clean up\n")
	} else {
		printNotice(out, "removed %d file(s), freed %.1f MB\n", removed, float64(freed)/1e6)
	}
	return nil
}
