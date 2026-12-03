package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"

	"github.com/getfusi/mini/internal/config"
)

type runConfig struct {
	Cfg         *config.Config
	Servers     config.Servers
	SettingsErr error
}

func loadRunConfig(configDir string) (runConfig, error) {
	cfg, settingsErr := config.LoadMainOrDefaults(configDir)
	servers, err := config.LoadServers(configDir)
	if err != nil {
		return runConfig{}, fmt.Errorf("load config: %w", err)
	}
	return runConfig{Cfg: cfg, Servers: servers, SettingsErr: settingsErr}, nil
}

func loadConfig(configDir string) (*config.Config, config.Servers, error) {
	rc, err := loadRunConfig(configDir)
	if err != nil {
		return nil, config.Servers{}, err
	}
	warnSettings(os.Stderr, rc.SettingsErr)
	return rc.Cfg, rc.Servers, nil
}

func warnSettings(out io.Writer, settingsErr error) {
	if settingsErr != nil {
		printNotice(out, "mini: %v\n%s\n", settingsErr, settingsFallback)
	}
}

const settingsFallback = "mini: using the default settings until that file is fixed"

func loadOneServer(configDir, name string, warnings io.Writer) (*config.Config, *config.ServerConfig, error) {
	cfg, settingsErr := config.LoadMainOrDefaults(configDir)
	warnSettings(warnings, settingsErr)
	sc, err := config.LoadServer(configDir, name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, unknownServer(name)
	}
	if err != nil {
		return nil, nil, err
	}
	if sc.ProjectionsErr != nil {
		warnUnprojected(warnings, *sc.ProjectionsErr)
	}
	return cfg, &sc, nil
}

func warnUnprojected(out io.Writer, se config.SourceError) {
	printNotice(out, "warning: skipping the projections of server %s: %v\n", se.ServerName, se.Err)
}

func unknownServer(name string) error {
	return fmt.Errorf(`no server named %q; run "mini ls" to see your servers`, name)
}
