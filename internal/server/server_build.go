package server

import (
	"log/slog"
	"os"
	"path/filepath"

	"github.com/getfusi/mini/internal/auth/provider"
	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/configui"
	"github.com/getfusi/mini/internal/ops"
	"github.com/getfusi/mini/internal/projection"
	"github.com/getfusi/mini/internal/registry"
	"github.com/getfusi/mini/internal/response"
)

// Params configures a new Server. Config, ConfigDir, and Logger are required.
type Params struct {
	Config          *config.Config
	ConfigDir       string
	Logger          *slog.Logger
	Clock           clock.Clock
	DaemonAuthToken string
	// ServeConfigPage sends a browser that finishes a login on to the config page; only the daemon sets it, since
	// the page must outlive the command that started the login.
	ServeConfigPage bool
	// SettingsErr is a config.yaml mini couldn't load, so Config holds the default settings.
	SettingsErr error
}

func New(p Params) *Server {
	requireParams(p)
	servers, err := config.LoadServers(p.ConfigDir)
	if err != nil {
		p.Logger.Warn("starting without projections", "err", err)
	}
	s := newServer(serverInitParams{
		Config: p.Config, ConfigDir: p.ConfigDir,
		Projections: loadedProjections(servers.Loaded), Logger: p.Logger,
	})
	applyParams(s, p)
	store := mustStore(storeInitParams{Config: p.Config, ConfigDir: p.ConfigDir, Logger: p.Logger, Clock: s.clock})
	s.store = store
	s.sessions = newSessionStore(s.clock)
	s.sessionsByFolder = newSessionStore(s.clock)
	return s
}

func requireParams(p Params) {
	if p.Config == nil {
		panic("server.Params.Config must not be nil")
	}
	if p.ConfigDir == "" {
		panic("server.Params.ConfigDir must not be empty")
	}
	if p.Logger == nil {
		panic("server.Params.Logger must not be nil")
	}
}

func applyParams(s *Server, p Params) {
	if p.Clock != nil {
		s.clock = p.Clock
	}
	s.daemonAuthToken = p.DaemonAuthToken
	s.settingsErr = p.SettingsErr
	if p.ServeConfigPage {
		s.configPage = configui.NewManager(configPageBackend{s}, s.clock)
	}
}

type serverInitParams struct {
	Config      *config.Config
	ConfigDir   string
	Projections map[string]map[string]*config.ProjectionConfig
	Logger      *slog.Logger
}

func newServer(p serverInitParams) *Server {
	s := &Server{
		cfg:              p.Config,
		configDir:        p.ConfigDir,
		reg:              registry.New(),
		upstreams:        newUpstreamSet(),
		startupChanged:   newBroadcast(),
		stopWaiting:      make(chan struct{}),
		projections:      newServerProjections(p.Projections),
		readFilters:      newFilterRunner(),
		projDefaults:     projection.DefaultsFrom(p.Config),
		logins:           newLogins(),
		logger:           p.Logger,
		clock:            clock.System(),
		providerRegistry: provider.NewRegistry(),
		catalogLogin:     ops.CatalogLoginURL,
	}
	return s
}

type storeInitParams struct {
	Config    *config.Config
	ConfigDir string
	Logger    *slog.Logger
	Clock     clock.Clock
}

func mustStore(p storeInitParams) *response.Store {
	storeCfg := response.StoreConfigFrom(p.Config, p.ConfigDir)
	storeCfg.Clock = p.Clock
	store, err := response.NewStore(storeCfg)
	if err == nil {
		return store
	}
	p.Logger.Error("failed to create response store, falling back to tmp", "err", err)
	storeCfg.Dir = filepath.Join(os.TempDir(), "mini-responses")
	store, err = response.NewStore(storeCfg)
	if err != nil {
		panic("failed to create fallback response store: " + err.Error())
	}
	return store
}
