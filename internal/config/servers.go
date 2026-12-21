package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type Servers struct {
	Loaded []ServerConfig
	Broken []SourceError
}

type SourceError struct {
	Path       string
	ServerName string
	Err        error
}

// LoadServers fails only when it can't list the server files: an empty result must mean no servers,
// never "couldn't look", or a reload would remove every running one.
func LoadServers(configDir string) (Servers, error) {
	paths, err := ServerDirFiles(configDir)
	if err != nil {
		return Servers{}, err
	}
	var servers Servers
	first := make(map[string]string)
	for _, path := range paths {
		name := serverNameFromPath(path)
		if kept, dup := first[strings.ToLower(name)]; dup {
			servers.Broken = append(
				servers.Broken,
				SourceError{Path: path, ServerName: name, Err: errCaseDuplicate(kept)},
			)
			continue
		}
		first[strings.ToLower(name)] = filepath.Base(path)
		sc, err := loadServerFile(configDir, path)
		if err != nil {
			servers.Broken = append(servers.Broken, SourceError{Path: path, ServerName: name, Err: err})
			continue
		}
		servers.Loaded = append(servers.Loaded, sc)
	}
	servers.Broken = append(servers.Broken, strayYMLFiles(configDir)...)
	return servers, nil
}

// A listing failure is ignored here because ServerDirFiles already reported it.
func strayYMLFiles(configDir string) []SourceError {
	dir := filepath.Join(configDir, "servers")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var stray []SourceError
	for _, e := range entries {
		name, ok := strings.CutSuffix(e.Name(), ".yml")
		if !ok || e.IsDir() {
			continue
		}
		stray = append(stray, SourceError{
			Path:       filepath.Join(dir, e.Name()),
			ServerName: name,
			Err:        errIgnoredYML(dir, name),
		})
	}
	return stray
}

func errIgnoredYML(dir, name string) error {
	if _, err := os.Stat(filepath.Join(dir, name+".yaml")); err == nil {
		return fmt.Errorf("servers/%s.yml is ignored: mini reads %s.yaml", name, name)
	}
	return fmt.Errorf("servers/%s.yml is ignored: rename it to %s.yaml", name, name)
}

func errCaseDuplicate(kept string) error {
	return fmt.Errorf("not loaded: its name matches %s in any case; delete or rename one of the two files", kept)
}

func ServerDirFiles(configDir string) ([]string, error) {
	dir := filepath.Join(configDir, "servers")
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list server files: %w", err)
	}
	var paths []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".yaml") {
			paths = append(paths, filepath.Join(dir, e.Name()))
		}
	}
	return paths, nil
}

func ServerNames(configDir string) ([]string, error) {
	paths, err := ServerDirFiles(configDir)
	if err != nil {
		return nil, err
	}
	names := make([]string, len(paths))
	for i, path := range paths {
		names[i] = serverNameFromPath(path)
	}
	return names, nil
}

func (s Servers) Find(name string) (ServerConfig, bool) {
	i := slices.IndexFunc(s.Loaded, func(sc ServerConfig) bool { return strings.EqualFold(sc.Name, name) })
	if i < 0 {
		return ServerConfig{}, false
	}
	return s.Loaded[i], true
}

func (s Servers) IsBroken(name string) bool {
	return slices.ContainsFunc(s.Broken, func(b SourceError) bool { return b.ServerName == name })
}

func (s Servers) BrokenProjections() []SourceError {
	var broken []SourceError
	for _, sc := range s.Loaded {
		if sc.ProjectionsErr != nil {
			broken = append(broken, *sc.ProjectionsErr)
		}
	}
	return broken
}

func (s Servers) Problems() []SourceError {
	return slices.Concat(s.Broken, s.BrokenProjections())
}

func (s Servers) HasProblems() bool {
	return len(s.Problems()) > 0
}

func (s Servers) IsEnabled(name string) bool {
	sc, ok := s.Find(name)
	return ok && sc.IsEnabled()
}

func LoadServer(configDir, name string) (ServerConfig, error) {
	sc, found, err := LookupServer(configDir, name)
	if err == nil && !found {
		err = fmt.Errorf("read %s: %w", ServerPath(configDir, name), fs.ErrNotExist)
	}
	return sc, err
}

// LookupServer returns found false with a nil error only when the server files were listed and none
// is name's: a listing error must never read as a deleted server.
func LookupServer(configDir, name string) (sc ServerConfig, found bool, err error) {
	path, err := existingServerPath(configDir, name)
	if errors.Is(err, fs.ErrNotExist) {
		return ServerConfig{}, false, nil
	}
	if err != nil {
		return ServerConfig{}, false, err
	}
	sc, err = loadServerFile(configDir, path)
	return sc, true, err
}

func existingServerPath(configDir, name string) (string, error) {
	if err := checkServerName(name, "the request"); err != nil {
		return "", err
	}
	file, err := FindServerFile(configDir, name)
	return file.Path, err
}

func loadServerFile(configDir, path string) (ServerConfig, error) {
	sc, err := loadServerConfig(path)
	if err != nil {
		return ServerConfig{}, err
	}
	mergeKnownAuth(configDir, sc)
	return *sc, nil
}

// mergeKnownAuth fills in Auth from a bundled default or a prior detection marker,
// but never overrides a server's own auth: block.
func mergeKnownAuth(dir string, sc *ServerConfig) {
	if sc.Auth != nil {
		if bundled := bundledAuth(*sc); bundled != nil && bundled.Type == AuthTypeOAuth2 &&
			sc.Auth.Issuer == "" && bundled.Issuer != "" {
			sc.Auth.Issuer = bundled.Issuer
		}
		return
	}
	if ac := bundledAuth(*sc); ac != nil {
		sc.Auth = ac
		return
	}
	MergeDetectedOAuth(dir, sc)
}

// MergeDetectedOAuth gives sc OAuth when mini detected it from a 401 and nothing else sets its auth.
func MergeDetectedOAuth(dir string, sc *ServerConfig) {
	// A marker can outlive the server that earned it, and an agent's server never gets OAuth.
	if sc.Auth == nil && !sc.AgentAdded && readServerMeta(dir, sc.Name).OAuthDetected {
		sc.Auth = &AuthConfig{Type: AuthTypeOAuth2}
	}
}
