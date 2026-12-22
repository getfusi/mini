//go:build test

package server

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
	"github.com/getfusi/mini/internal/configui"
	"github.com/getfusi/mini/internal/testutil"
)

func TestConfigPageBackend_aMistakeInTheFileShowsTheSettingsInUseAndRefusesApplyUntilItsFixed(t *testing.T) {
	srv := newInternalTestServer(t)
	inUse := &config.PermissionsConfig{
		NewTools: "disabled", Tools: map[string]config.Permission{"getData": "enabled"},
	}
	addConnectedServer(t, srv, config.ServerConfig{Name: "svc", Command: "echomcp", Permissions: inUse})
	broken := "command: echomcp\ntool_timeout: soon\npermissions: {tools: {drop: enabled}}\n"
	writeServerFile(t, srv, broken)

	view, err := configPageBackend{srv}.Server("svc")
	_, applyErr := configPageBackend{srv}.ApplyPermissions("svc", configui.ApplyRequest{
		Tools: map[string]config.Permission{"drop": "enabled"}, Loaded: &view.Permissions,
	})
	file := string(testutil.ReadFile(t, config.ServerPath(srv.configDir, "svc")))
	writeServerFile(t, srv, "command: echomcp\n")
	fixed, fixedErr := configPageBackend{srv}.Server("svc")

	if err != nil || !reflect.DeepEqual(&view.Permissions, inUse) {
		t.Errorf(
			"permissions with a mistake in the file = %+v, %v; want those in use, %+v",
			view.Permissions,
			err,
			inUse,
		)
	}
	if !errors.Is(applyErr, configui.ErrFileHasMistake) || file != broken {
		t.Errorf("Apply = %v, file %q; want ErrFileHasMistake and the file as it was", applyErr, file)
	}
	if fixedErr != nil || !fixed.Permissions.SameAs(nil) || fixed.ConfigProblem != nil {
		t.Errorf("after the fix: %+v, %v; want the file's own settings and no problem", fixed, fixedErr)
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
