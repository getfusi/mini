//go:build test

package server

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
	"github.com/getfusi/mini/internal/testutil"
	"github.com/getfusi/mini/internal/transport"
)

func TestApplyServerFile_keepsServersAndProjectionsWhileTheServerFilesCantBeListed(t *testing.T) {
	srv := newInternalTestServer(t)
	if err := srv.AddConnection(
		t.Context(),
		config.ServerConfig{Name: "svc"},
		&transport.FakeConnection{},
	); err != nil {
		t.Fatal(err)
	}
	srv.projections.setAll("svc", map[string]*config.ProjectionConfig{"getData": {Alias: "fetch"}})
	configtest.WriteServer(t, srv.configDir, config.ServerConfig{Name: "svc", Command: "run"})
	serversDir := filepath.Join(srv.configDir, "servers")
	if err := os.Chmod(serversDir, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(serversDir, 0o700); err != nil {
			t.Error(err)
		}
	})

	srv.applyServerFile("svc")

	if !srv.isKnownServer("svc") {
		t.Error("svc was removed because its servers dir couldn't be listed, as if every server file were gone")
	}
	if !srv.projections.has("svc") {
		t.Error("svc's projections were dropped because its servers dir couldn't be listed")
	}
}

func TestConfigReload_aServerBusyAtThePollKeepsItsAliasUntilItsURLEditApplies(t *testing.T) {
	srv, fc := newRetryTestServer(t)
	installAliasedPing(t, srv, "old")
	checked := make(chan struct{}, 8)
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() { defer close(stopped); srv.runConfigReload(ctx, func() { checked <- struct{}{} }) }()
	t.Cleanup(func() { cancel(); <-stopped })
	testutil.WaitForReceive(t, checked, "the first poll check")

	configtest.WriteServer(t, srv.configDir, svcWithPingAlias("run-v2", "new"))
	unlock := srv.serverLocks.lock("svc")
	fc.Advance(configPollInterval)
	testutil.WaitForReceive(t, checked, "the poll check while svc is busy")

	if got := registeredToolNames(srv); !slices.Equal(got, []string{"svc.old"}) {
		t.Errorf("tools while svc is busy = %v, want [svc.old]: the running server took the edit's alias", got)
	}
	unlock()
	fc.Advance(configPollInterval)
	testutil.WaitForReceive(t, checked, "the poll check after svc is free")

	if got := runningCommand(srv, "svc"); got != "run-v2" {
		t.Errorf("running svc's command = %q, want run-v2 from the edit", got)
	}
	if rule := srv.projections.exactRule("svc", "ping"); rule == nil || rule.Alias != "new" {
		t.Errorf("live ping rule = %+v, want alias new", rule)
	}
}

func TestReloadServerFiles_waitsForABusyServerThenAppliesItsAlias(t *testing.T) {
	srv := newInternalTestServer(t)
	installAliasedPing(t, srv, "old")
	configtest.WriteServer(t, srv.configDir, svcWithPingAlias("run", "check"))
	unlock := srv.serverLocks.lock("svc")
	var reply any
	done := make(chan struct{})
	go func() { defer close(done); reply, _ = srv.reloadServerFiles() }()
	waitUntil(
		t,
		"reload waits for svc or finishes",
		func() bool { return srv.NameLockCallers("svc") == 2 || isClosed(done) },
	)

	if isClosed(done) {
		t.Error("reload finished while svc was busy, skipping its edit")
	}
	unlock()
	<-done

	want := map[string]any{"ok": true, "loaded": map[string]int{"svc": 1}}
	if !reflect.DeepEqual(reply, want) {
		t.Errorf("reload reply = %v, want %v", reply, want)
	}
	if got := registeredToolNames(srv); !slices.Equal(got, []string{"svc.check"}) {
		t.Errorf("tools after reload = %v, want [svc.check]", got)
	}
}

func installAliasedPing(t *testing.T, srv *Server, alias string) {
	t.Helper()
	configtest.WriteServer(t, srv.configDir, svcWithPingAlias("run", alias))
	sc, err := config.LoadServer(srv.configDir, "svc")
	if err != nil {
		t.Fatal(err)
	}
	conn := &transport.FakeConnection{
		Tools: []transport.ToolDefinition{{Name: "ping", InputSchema: json.RawMessage(`{}`)}},
	}
	if err := srv.AddConnection(t.Context(), sc, conn); err != nil {
		t.Fatal(err)
	}
}

func svcWithPingAlias(command, alias string) config.ServerConfig {
	return config.ServerConfig{
		Name:        "svc",
		Command:     command,
		Projections: map[string]*config.ProjectionConfig{"ping": {Alias: alias}},
	}
}

func runningCommand(srv *Server, name string) string {
	u := srv.upstreams.get(name)
	if u == nil {
		return ""
	}
	u.mu.RLock()
	defer u.mu.RUnlock()
	return u.cfg.Command
}

func TestBrokenServerOutcome_keepsTheConfigOfAServerMiniLoadedBefore(t *testing.T) {
	srv := newInternalTestServer(t)
	srv.startNeverConnecting(config.ServerConfig{Name: "unconnected", Command: "run"})

	if got := srv.brokenServerOutcome("unconnected"); got != "keeping the config it last loaded" {
		t.Errorf("outcome for a configured server with no upstream = %q, want its last config kept", got)
	}
	if got := srv.brokenServerOutcome("never-started"); got != "skipping the server" {
		t.Errorf("outcome for a server mini never started = %q, want it skipped", got)
	}
}
