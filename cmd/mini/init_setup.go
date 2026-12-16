package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/getfusi/mini/cmd/mini/initcmd"
	"github.com/getfusi/mini/internal/agents"
	"github.com/getfusi/mini/internal/catalog"
)

func setupFromFlags(configDir string, f initFlags) (initcmd.Setup, error) {
	if f.addGiven && len(nonBlankNames(f.add)) == 0 {
		return initcmd.Setup{}, errEmptyAdd
	}
	entries, err := flagCatalog(f)
	if err != nil {
		return initcmd.Setup{}, err
	}
	requested, err := requestedCatalogEntries(f, entries)
	if err != nil {
		return initcmd.Setup{}, err
	}
	sources, err := importSources(f)
	if err != nil {
		return initcmd.Setup{}, err
	}
	return initcmd.Setup{
		ConfigDir:       configDir,
		Import:          sources,
		Add:             requested,
		AgentsToConnect: agentsToConnect(),
		SelfPath:        selfPath(),
	}, nil
}

func selfPath() string {
	path, _ := os.Executable() //nolint:errcheck // without it, mini's own entry is recognized by its command name alone
	return path
}

func agentsToConnect() []agents.Agent {
	home, _ := os.UserHomeDir() //nolint:errcheck // without a home there are no agents to show how to connect
	return initcmd.ConnectableAgents(knownAgentsIn(home))
}

func knownAgentsIn(home string) []agents.Agent {
	if home == "" {
		return nil
	}
	return agents.Known(home)
}

func flagCatalog(f initFlags) ([]catalog.Entry, error) {
	if !f.addGiven {
		return nil, nil
	}
	return publishedCatalogSource().entries()
}

func missingSourceError(source agents.Agent) error {
	if givenAsPath := source.Name == source.ConfigPath; givenAsPath {
		return fmt.Errorf("%s: file not found", source.ConfigPath)
	}
	return fmt.Errorf("%s has no MCP settings at %s, so there is nothing to import", source.Name, source.ConfigPath)
}

func importSources(f initFlags) ([]agents.Agent, error) {
	switch {
	case f.importAll:
		return agents.Detect(), nil
	case f.from == "":
		return nil, nil
	}
	source, err := resolveFromSource(f.from)
	if err != nil {
		return nil, err
	}
	servers, err := source.Read(source.ConfigPath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, missingSourceError(source)
	}
	if err != nil {
		return nil, err
	}
	source.Read = func(string) (map[string]agents.Server, error) { return servers, nil }
	return []agents.Agent{source}, nil
}
