package main

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"slices"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/shellenv"
)

type shellEnvParams struct {
	ConfigDir string
	Servers   config.Servers
	Logger    *slog.Logger
}

func fillEnvFromShellProfile(ctx context.Context, p shellEnvParams) (config.Servers, error) {
	names := config.MissingEnvNames(p.Servers.Loaded)
	if len(names) == 0 {
		return p.Servers, nil
	}
	shell := shellenv.LoginShell(ctx)
	if shell == "" {
		return p.Servers, nil
	}
	vars, err := shellenv.Read(ctx, shellenv.Params{Shell: shell, Names: names, Timeout: shellenv.Timeout})
	config.UseShellEnv(config.ShellEnv{Vars: vars, Err: err})
	logShellEnv(p.Logger, names, shellEnvResult{Vars: vars, Err: err})
	servers, err := config.LoadServers(p.ConfigDir)
	if err != nil {
		return config.Servers{}, fmt.Errorf("load config: %w", err)
	}
	return servers, nil
}

type shellEnvResult struct {
	Vars map[string]string
	Err  error
}

func logShellEnv(logger *slog.Logger, names []string, r shellEnvResult) {
	if r.Err != nil {
		logger.Warn("couldn't read variables from the shell profile", "names", names, "err", r.Err)
		return
	}
	logger.Info("read variables from the shell profile", "found", slices.Sorted(maps.Keys(r.Vars)))
}
