//go:build test

package server

import (
	"errors"
	"maps"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/getfusi/mini/internal/auth"
	"github.com/getfusi/mini/internal/auth/authtest"
	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
	"github.com/getfusi/mini/internal/configui"
	"github.com/getfusi/mini/internal/testutil"
	"github.com/getfusi/mini/internal/transport"
)

func connectingServer(srv *Server) *upstreamServer {
	return srv.startNeverConnecting(config.ServerConfig{Name: "svc", URL: "https://mcp.example.com/mcp"})
}

func registerLogin(srv *Server, committed bool) {
	flow := newAuthFlow(func() {}, nil, "svc")
	flow.committed = committed
	srv.logins.store(flow)
}

func writeServerFile(t *testing.T, srv *Server, data string) {
	t.Helper()
	testutil.WriteFile(t, config.ServerPath(srv.configDir, "svc"), data)
}

type wantView struct {
	state      configui.State
	retrying   bool
	missingEnv []string
	untrusted  bool
	unreadable bool
}

func TestConfigPageBackend_showsEachServerInTheStateItIsIn(t *testing.T) {
	for name, tc := range map[string]struct {
		setUp func(*testing.T, *Server)
		want  wantView
	}{
		"logging in over a ready server": {setUp: func(t *testing.T, srv *Server) {
			addConnectedServer(t, srv, config.ServerConfig{Name: "svc"})
			registerLogin(srv, false)
		}, want: wantView{state: configui.StateLoggingIn}},
		"logging in over one that needs a login": {setUp: func(_ *testing.T, srv *Server) {
			srv.recordFailure(connectingServer(srv), needsLoginStatus{})
			registerLogin(srv, false)
		}, want: wantView{state: configui.StateLoggingIn}},
		"login saved, next connect not in yet": {setUp: func(_ *testing.T, srv *Server) {
			srv.recordFailure(connectingServer(srv), needsLoginStatus{})
			registerLogin(srv, true)
		}, want: wantView{state: configui.StateConnecting}},
		"connecting": {setUp: func(_ *testing.T, srv *Server) {
			srv.startNeverConnecting(config.ServerConfig{Name: "svc"})
		}, want: wantView{state: configui.StateConnecting}},
		"still retrying past the startup hold": {setUp: func(_ *testing.T, srv *Server) {
			fc := clock.NewFake()
			srv.clock = fc
			connectingServer(srv)
			fc.Advance(startupHold)
		}, want: wantView{state: configui.StateConnecting, retrying: true}},
		"needs a login": {setUp: func(_ *testing.T, srv *Server) {
			srv.recordFailure(connectingServer(srv), needsLoginStatus{})
		}, want: wantView{state: configui.StateNeedsLogin}},
		"needs a token": {setUp: func(_ *testing.T, srv *Server) {
			srv.recordFailure(connectingServer(srv), needsTokenStatus{})
		}, want: wantView{state: configui.StateNeedsToken}},
		"needs an environment variable": {setUp: func(_ *testing.T, srv *Server) {
			srv.recordFailure(connectingServer(srv), needsEnvStatus{envVars: []string{"API_KEY"}})
		}, want: wantView{state: configui.StateFailed, missingEnv: []string{"API_KEY"}}},
		"added by an agent, not trusted": {setUp: func(_ *testing.T, srv *Server) {
			srv.recordFailure(connectingServer(srv), notTrustedStatus{})
		}, want: wantView{state: configui.StateFailed, untrusted: true}},
		"in its file, not loaded yet": {setUp: func(t *testing.T, srv *Server) {
			configtest.WriteServer(t, srv.configDir, config.ServerConfig{Name: "svc", URL: "https://mcp.example.com/mcp"})
		}, want: wantView{state: configui.StateConnecting}},
		"turned off in its file": {setUp: func(t *testing.T, srv *Server) {
			off := false
			configtest.WriteServer(t, srv.configDir, config.ServerConfig{
				Name: "svc", URL: "https://mcp.example.com/mcp", Enabled: &off,
			})
		}, want: wantView{state: configui.StateDisabled}},
		"file half-written": {setUp: func(t *testing.T, srv *Server) {
			writeServerFile(t, srv, "transport: http\n")
		}, want: wantView{state: configui.StateFailed, unreadable: true}},
		"file not YAML": {setUp: func(t *testing.T, srv *Server) {
			writeServerFile(t, srv, "{{{ not yaml")
		}, want: wantView{state: configui.StateFailed, unreadable: true}},
	} {
		t.Run(name, func(t *testing.T) {
			srv := newInternalTestServer(t)
			tc.setUp(t, srv)

			view, err := configPageBackend{srv}.Server("svc")

			got := wantView{
				state:      view.State,
				retrying:   view.Retrying,
				missingEnv: view.MissingEnv,
				untrusted:  view.Untrusted,
				unreadable: view.Unreadable,
			}
			if err != nil || !sameView(got, tc.want) {
				t.Errorf("Server(svc) = %+v, %v; want %+v", got, err, tc.want)
			}
			if len(view.MissingEnv) > 0 &&
				view.UnsetEnvRemedy != config.UnsetEnvRemedy(view.MissingEnv, view.ConfigFile) {
				t.Errorf(
					"unset_env_remedy = %q, want mini status's remedy for %v",
					view.UnsetEnvRemedy,
					view.MissingEnv,
				)
			}
			if view.ConfigFile != config.ServerPath(srv.configDir, "svc") ||
				(view.State != configui.StateReady) != (len(view.Tools) == 0) {
				t.Errorf("config_file %q, %d tools in state %s; want the file's path, and tools only when ready",
					view.ConfigFile, len(view.Tools), view.State)
			}
		})
	}
}

func sameView(a, b wantView) bool {
	return a.state == b.state && a.retrying == b.retrying && slices.Equal(a.missingEnv, b.missingEnv) &&
		a.untrusted == b.untrusted && a.unreadable == b.unreadable
}

func addConnectedServer(t *testing.T, srv *Server, cfg config.ServerConfig) {
	t.Helper()
	conn := &transport.FakeConnection{Tools: []transport.ToolDefinition{{Name: "getData"}, {Name: "drop"}}}
	if err := srv.AddConnection(t.Context(), cfg, conn); err != nil {
		t.Fatal(err)
	}
}

func TestConfigPageBackend_listsAReadyServersToolsWithTheirPermissions(t *testing.T) {
	srv := newInternalTestServer(t)
	addConnectedServer(
		t,
		srv,
		config.ServerConfig{
			Name:        "svc",
			Permissions: &config.PermissionsConfig{Tools: map[string]config.Permission{"drop": "disabled"}},
		},
	)

	view, err := configPageBackend{srv}.Server("svc")

	got := map[string]config.Permission{}
	for _, tool := range view.Tools {
		got[tool.Name] = tool.Permission
	}
	want := map[string]config.Permission{"getData": "enabled", "drop": "disabled"}
	if err != nil || view.State != configui.StateReady || !maps.Equal(got, want) {
		t.Errorf("Server(svc) = %+v, %v; want ready with getData enabled and drop disabled", view, err)
	}
}

func TestConfigPageBackend_namesAURLServersHostAloneAndNoHostForAStdioServer(t *testing.T) {
	srv := newInternalTestServer(t)
	addConnectedServer(
		t,
		srv,
		config.ServerConfig{Name: "svc", URL: "https://me:secret@mcp.example.com:8443/mcp?key=k#frag"},
	)
	addConnectedServer(t, srv, config.ServerConfig{Name: "local", Command: "echomcp"})

	remote, remoteErr := configPageBackend{srv}.Server("svc")
	local, localErr := configPageBackend{srv}.Server("local")

	if remoteErr != nil || remote.Host != "mcp.example.com:8443" {
		t.Errorf(
			"Server(svc).Host = %q (%v), want mcp.example.com:8443 with no userinfo, path or query",
			remote.Host,
			remoteErr,
		)
	}
	if localErr != nil || local.Host != "" {
		t.Errorf("Server(local).Host = %q (%v), want none for a stdio server", local.Host, localErr)
	}
}

func TestConfigPageBackend_describesAMistakeInTheServersFileAndWhatStillApplies(t *testing.T) {
	rules := map[string]*config.ProjectionConfig{"getData": {Exclude: []string{"a"}}}
	cases := map[string]struct {
		file       string
		live       map[string]*config.ProjectionConfig
		notRunning bool
		want       *configui.ConfigProblem
	}{
		"trimming rules, with none in use; a URL loses its secrets": {
			file: "command: echomcp\nprojections: {getData: {format: 'https://me:secret@h/p?k=1'}}\n",
			want: &configui.ConfigProblem{
				OnlyTrimmingRules: true,
				Rule:              "getData",
				Detail:            `parse svc.yaml: projection getData: format: invalid response format "https://h/p": must be "json" or "toon"`,
			},
		},
		"trimming rules, with the previous ones in use; a secret typed as a value stays hidden": {
			file: "command: echomcp\nprojections: {getData: {exclude: lin_api_secret}}\n", live: rules,
			want: &configui.ConfigProblem{
				OnlyTrimmingRules: true,
				Rule:              "getData",
				UsesPrevious:      true,
				Detail:            "parse svc.yaml: projection getData: yaml: unmarshal errors:\n  line 2: cannot unmarshal !!str into []string",
			},
		},
		"another setting": {
			file: "command: echomcp\ntool_timeout: soon\n",
			want: &configui.ConfigProblem{
				UsesPrevious: true,
				Detail:       "invalid tool_timeout in svc.yaml: use a number and a unit, like 30s or 5m, or 0 for no limit",
			},
		},
		"another setting, but nothing runs, so the page says the file is unreadable": {
			file: "command: echomcp\ntool_timeout: soon\n", notRunning: true,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			srv := newInternalTestServer(t)
			if !tc.notRunning {
				addConnectedServer(t, srv, config.ServerConfig{Name: "svc", Command: "echomcp"})
			}
			srv.projections.setServer("svc", tc.live)
			writeServerFile(t, srv, tc.file)

			view, err := configPageBackend{srv}.Server("svc")

			if err != nil || !reflect.DeepEqual(view.ConfigProblem, tc.want) {
				t.Errorf("config problem = %+v, %v; want %+v", view.ConfigProblem, err, tc.want)
			}
		})
	}
}

func TestConfigPageBackend_aRunningServersDeletedFileIsNotAMistake(t *testing.T) {
	srv := newInternalTestServer(t)
	addConnectedServer(t, srv, config.ServerConfig{Name: "svc", Command: "echomcp"})

	view, err := configPageBackend{srv}.Server("svc")

	if err != nil || view.State != configui.StateReady || view.ConfigProblem != nil {
		t.Errorf("Server(svc) = %+v, %v; want ready with no config problem", view, err)
	}
}

func TestConfigPageBackend_namesTheHostWhileALoginIsInTheBrowser(t *testing.T) {
	srv := newInternalTestServer(t)
	connectingServer(srv)
	registerLogin(srv, false)

	view, err := configPageBackend{srv}.Server("svc")

	if err != nil || view.State != configui.StateLoggingIn || view.Host != "mcp.example.com" {
		t.Errorf("Server(svc) = %+v, %v; want logging in with host mcp.example.com", view, err)
	}
}

func TestConfigPageBackend_aServerWithNoFileAndNothingRunningIsUnknown(t *testing.T) {
	srv := newInternalTestServer(t)

	_, err := configPageBackend{srv}.Server("gone")
	_, applyErr := configPageBackend{srv}.ApplyPermissions("gone", configui.ApplyRequest{Loaded: nothingDisabled})

	if !errors.Is(err, configui.ErrUnknownServer) || !errors.Is(applyErr, configui.ErrUnknownServer) {
		t.Errorf("Server(gone) = %v, and Apply = %v; want ErrUnknownServer from both", err, applyErr)
	}
}

func TestConfigPageBackend_afterALoginShowsConnectingUntilTheNewConnectionIsReady(t *testing.T) {
	srv := newInternalAuthTestServer(t)
	t.Cleanup(srv.Close)
	upstream := authtest.NewOAuthMCPServer(
		t,
		authtest.OAuthMCPServerParams{AuthServerURL: authtest.NewTokenServer(t).Srv.URL, BlockConnecting: true},
	)
	sc := config.ServerConfig{Name: "svc", Transport: "http", URL: upstream.URL}
	srv.startNeverConnecting(sc)
	srv.recordFailure(srv.upstreams.get("svc"), needsLoginStatus{})

	startCompletedAuthFlow(t, srv, sc)
	testutil.WaitForReceive(t, upstream.Connecting, "the login's reconnect to reach the upstream")
	during, _ := configPageBackend{srv}.Server("svc")
	upstream.UnblockConnecting()

	if during.State != configui.StateConnecting {
		t.Errorf("state while the new connection is blocked = %s, want connecting", during.State)
	}
	for {
		changed := srv.startupChanged.wait()
		if view, _ := (configPageBackend{srv}).Server("svc"); view.State == configui.StateReady {
			return
		}
		testutil.WaitForReceive(t, changed, "the page to read ready once the new connection is in")
	}
}

func TestConfigPageBackend_aSavedLoginReadsConnectingUntilItsReplaceIsIn(t *testing.T) {
	srv := newInternalAuthTestServer(t)
	t.Cleanup(srv.Close)
	upstream := authtest.NewOAuthMCPServer(
		t,
		authtest.OAuthMCPServerParams{AuthServerURL: authtest.NewTokenServer(t).Srv.URL},
	)
	srv.upstreams.mu.Lock() // parks the login at its swap
	unlocked := false
	unlock := func() {
		if !unlocked {
			unlocked = true
			srv.upstreams.mu.Unlock()
		}
	}
	defer unlock()

	startCompletedAuthFlow(t, srv, config.ServerConfig{Name: "svc", Transport: "http", URL: upstream.URL})
	waitForSavedLogin(t, srv.configDir, "svc")
	stage := srv.logins.stage("svc")
	unlock()

	if stage != loginFinishing {
		t.Errorf("login stage between its commit and its swap = %v, want finishing, so the page keeps polling", stage)
	}
}

// From the token's write to the swap nothing takes upstreams.mu, so a login is then before its swap or blocked in it.
func waitForSavedLogin(t *testing.T, configDir, name string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := auth.LoadLogin(configDir, name); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the login never saved its token")
		}
		runtime.Gosched()
	}
}

func TestConfigPageBackend_aCommandThatCantRunSaysSoUntilItsFileIsFixed(t *testing.T) {
	srv := newInternalTestServer(t)
	broken := config.ServerConfig{Name: "svc", Command: filepath.Join(t.TempDir(), "does-not-exist")}
	configtest.WriteServer(t, srv.configDir, broken)
	srv.start(broken)

	failed := waitForPageView(t, srv, func(v configui.ServerView) bool { return v.CommandProblem != "" })
	configtest.WriteServer(
		t,
		srv.configDir,
		config.ServerConfig{Name: "svc", Command: testutil.Binary(t, "ECHOMCP_BIN")},
	)
	srv.applyServerFile("svc")
	waitForPageView(t, srv, func(v configui.ServerView) bool { return v.State == configui.StateReady })

	if failed.State != configui.StateConnecting || failed.Command != broken.Command ||
		failed.CommandProblem != configui.CommandMissing {
		t.Errorf("after a failed start: %+v; want connecting, naming the missing command", failed)
	}
}

func waitForPageView(t *testing.T, srv *Server, done func(configui.ServerView) bool) configui.ServerView {
	t.Helper()
	for {
		changed := srv.startupChanged.wait()
		if view, _ := (configPageBackend{srv}).Server("svc"); done(view) {
			return view
		}
		testutil.WaitForReceive(t, changed, "the server's page view to change")
	}
}

func TestConfigPageBackend_aCommandNotOnMinisPathSaysToInstallItOrNameItsPath(t *testing.T) {
	srv := newInternalTestServer(t)
	sc := config.ServerConfig{Name: "svc", Command: "mini-test-no-such-command"}
	configtest.WriteServer(t, srv.configDir, sc)
	srv.start(sc)

	view := waitForPageView(t, srv, func(v configui.ServerView) bool { return v.CommandProblem != "" })

	if view.CommandProblem != configui.CommandNotOnPath || view.Command != sc.Command {
		t.Errorf("after a failed start: %+v; want the command reported as not on mini's PATH", view)
	}
}

func TestConfigPageBackend_applyDisablesForAgentsBeforeItRepliesWithoutAReconnect(t *testing.T) {
	srv := newInternalTestServer(t)
	sc := config.ServerConfig{
		Name: "svc", Command: testutil.Binary(t, "ECHOMCP_BIN"),
		Permissions: &config.PermissionsConfig{Tools: map[string]config.Permission{"retired": "disabled"}},
	}
	configtest.WriteServer(t, srv.configDir, sc)
	srv.start(sc)
	srv.WaitForOpenLoops()
	running := srv.upstreams.get("svc")

	view, err := configPageBackend{srv}.ApplyPermissions("svc", configui.ApplyRequest{
		Tools: map[string]config.Permission{"echo": "disabled"}, Remove: []string{"retired"}, Loaded: sc.Permissions,
	})

	if err != nil || srv.ToolCount("svc") != 0 || srv.upstreams.get("svc") != running {
		t.Fatalf("after Apply: %v, %d tools for agents, reconnected %v; want echo disabled in place",
			err, srv.ToolCount("svc"), srv.upstreams.get("svc") != running)
	}
	if view.Permissions.Enables("echo") || len(view.Tools) != 1 || view.Tools[0].Permission != "disabled" {
		t.Errorf("view after Apply = %+v; want echo disabled in the saved permissions and in the tool list", view)
	}
	if view.Permissions.Lists("retired") {
		t.Errorf("saved permissions = %+v, want retired's line removed", view.Permissions)
	}
}

func TestConfigPageBackend_switchingNewToolsOffKeepsTodaysToolsEnabled(t *testing.T) {
	srv := newInternalTestServer(t)
	sc := config.ServerConfig{Name: "svc", Command: testutil.Binary(t, "ECHOMCP_BIN")}
	configtest.WriteServer(t, srv.configDir, sc)
	srv.start(sc)
	srv.WaitForOpenLoops()

	view, err := configPageBackend{srv}.ApplyPermissions("svc", configui.ApplyRequest{
		NewTools: "disabled", Loaded: nothingDisabled,
	})

	if err != nil || srv.ToolCount("svc") != 1 {
		t.Fatalf("after switching new tools off: %v, %d tools for agents; want echo kept", err,
			srv.ToolCount("svc"))
	}
	if view.Permissions.NewTools != "disabled" || view.Permissions.Tools["echo"] != "enabled" ||
		len(view.Tools) != 1 || view.Tools[0].Permission != "enabled" {
		t.Errorf("view after Apply = %+v; want new_tools disabled and a line that keeps echo enabled", view)
	}
}

var nothingDisabled = &config.PermissionsConfig{}

func TestConfigPageBackend_applyRefusesWhenTheFileChangedAfterThePageLoaded(t *testing.T) {
	srv := newInternalTestServer(t)
	writeServerFile(t, srv, "command: mini\npermissions:\n  tools: {a: disabled}\n")
	path := config.ServerPath(srv.configDir, "svc")
	before := string(testutil.ReadFile(t, path))

	_, err := configPageBackend{srv}.ApplyPermissions("svc", configui.ApplyRequest{
		Tools: map[string]config.Permission{"b": "disabled"}, Loaded: nothingDisabled,
	})

	if !errors.Is(err, configui.ErrChangedSinceLoad) {
		t.Errorf("Apply over a file that changed since load = %v, want ErrChangedSinceLoad", err)
	}
	if after := string(testutil.ReadFile(t, path)); after != before {
		t.Errorf("file after the refused Apply:\n%s\nwant it unchanged:\n%s", after, before)
	}
}

func TestConfigPageBackend_applyToAFileMiniCantRewriteNamesTheFile(t *testing.T) {
	srv := newInternalTestServer(t)
	startListing(srv, config.ServerConfig{Name: "svc", Command: "run"}, "b")
	writeServerFile(t, srv, "command: mini\npermissions:\n  tools: &tools {a: disabled}\nheaders: *tools\n")

	_, err := configPageBackend{
		srv,
	}.ApplyPermissions(
		"svc",
		configui.ApplyRequest{
			Tools:  map[string]config.Permission{"b": "disabled"},
			Loaded: &config.PermissionsConfig{Tools: map[string]config.Permission{"A": "disabled"}},
		},
	)

	if !errors.Is(err, configui.ErrCannotSave) ||
		!strings.Contains(err.Error(), config.ServerPath(srv.configDir, "svc")) {
		t.Errorf("Apply to an anchored file = %v, want ErrCannotSave naming the file", err)
	}
}

func TestConfigPageBackend_applyTellsAgentsTheToolsChangedBeforeItReplies(t *testing.T) {
	srv := newInternalTestServer(t)
	sc := config.ServerConfig{Name: "svc", Command: "run"}
	configtest.WriteServer(t, srv.configDir, sc)
	startListing(srv, sc, "ping")
	stream := readyAgentStream(srv)

	_, err := configPageBackend{srv}.ApplyPermissions("svc", configui.ApplyRequest{
		Tools: map[string]config.Permission{"ping": "disabled"}, Loaded: nothingDisabled,
	})
	if err != nil {
		t.Fatal(err)
	}

	if got := receiveCount(stream); got != 1 {
		t.Errorf("disabling svc's only tool sent %d tools/list_changed by the time Apply replied, want 1", got)
	}
}

func TestConfigPageBackend_applyBeforeTheServerConnectsSavesNothing(t *testing.T) {
	srv := newInternalTestServer(t)
	writeServerFile(t, srv, "command: mini\n")

	_, err := configPageBackend{
		srv,
	}.ApplyPermissions(
		"svc",
		configui.ApplyRequest{NewTools: "disabled", Loaded: nothingDisabled},
	)

	file := string(testutil.ReadFile(t, config.ServerPath(srv.configDir, "svc")))
	if !errors.Is(err, configui.ErrNotConnected) || file != "command: mini\n" {
		t.Errorf("Apply = %v, file %q; want it refused", err, file)
	}
}
