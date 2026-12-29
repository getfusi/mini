package registry_test

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/registry"
	"github.com/getfusi/mini/internal/transport"
)

func defs(names ...string) []transport.ToolDefinition {
	out := make([]transport.ToolDefinition, len(names))
	for i, n := range names {
		out[i] = transport.ToolDefinition{Name: n, Description: "desc for " + n, InputSchema: json.RawMessage(`{}`)}
	}
	return out
}

func serverParams(name string, d []transport.ToolDefinition, perm *config.PermissionsConfig) registry.ServerParams {
	return registry.ServerParams{Name: name, Defs: d, Perm: perm}
}

func TestAddAndLookup(t *testing.T) {
	reg := registry.New()
	reg.AddServer(serverParams("ci", defs("getBuild", "listBuilds"), nil))

	e, err := reg.Lookup("ci.getBuild")
	if err != nil {
		t.Fatal(err)
	}
	if e.FullName != "ci.getBuild" {
		t.Fatalf("expected ci.getBuild, got %s", e.FullName)
	}
}

func TestLookupMissing(t *testing.T) {
	reg := registry.New()
	_, err := reg.Lookup("ci.nope")
	if err == nil {
		t.Fatal("expected error for unknown tool")
	}
}

func TestDisabledToolsNotIndexed(t *testing.T) {
	reg := registry.New()
	perm := &config.PermissionsConfig{Tools: map[string]config.Permission{"adminSettings": "disabled"}}
	reg.AddServer(serverParams("ci", defs("getBuild", "adminSettings"), perm))

	all := reg.AllFull()
	for _, e := range all {
		if e.FullName == "ci.adminSettings" {
			t.Fatal("disabled tool should not appear in All()")
		}
	}
}

func TestRemoveServer(t *testing.T) {
	reg := registry.New()
	reg.AddServer(serverParams("ci", defs("getBuild"), nil))
	reg.RemoveServer("ci")

	_, err := reg.Lookup("ci.getBuild")
	if err == nil {
		t.Fatal("expected error after server removal")
	}
}

func TestAllFull_keepsEachServersOrderWithServersSortedByName(t *testing.T) {
	reg := registry.New()
	web := registry.ServerParams{
		Name:            "web",
		Defs:            defs("search", "open", "click"),
		AliasByToolName: map[string]string{"open": "browse"},
	}
	webWithoutSearch := web
	webWithoutSearch.Perm = &config.PermissionsConfig{Tools: map[string]config.Permission{"search": "disabled"}}
	reg.ReplaceServer(webWithoutSearch)
	reg.ReplaceServer(serverParams("files", defs("write", "append", "read"), nil))

	files := []string{"files.write", "files.append", "files.read"}
	assertListedOrder(t, reg, append(files, "web.browse", "web.click"))

	reg.ReplaceServer(web)
	assertListedOrder(t, reg, append(files, "web.search", "web.browse", "web.click"))
}

func assertListedOrder(t *testing.T, reg *registry.Registry, want []string) {
	t.Helper()
	// One read could match by luck if the servers came out in random map order.
	for range 50 {
		if got := fullNames(reg.AllFull()); !slices.Equal(got, want) {
			t.Fatalf("AllFull = %v, want %v", got, want)
		}
	}
}

func TestServerNames(t *testing.T) {
	reg := registry.New()
	reg.AddServer(serverParams("alpha", defs("t1"), nil))
	reg.AddServer(serverParams("beta", defs("t2"), nil))

	names := reg.ServerNames()
	if len(names) != 2 {
		t.Fatalf("expected 2 server names, got %d: %v", len(names), names)
	}
	found := map[string]bool{}
	for _, n := range names {
		found[n] = true
	}
	if !found["alpha"] || !found["beta"] {
		t.Errorf("missing expected server names, got: %v", names)
	}
}

func TestToolCount(t *testing.T) {
	reg := registry.New()
	reg.AddServer(serverParams("ci", defs("a", "b", "c"), nil))

	if got := reg.ToolCount("ci"); got != 3 {
		t.Errorf("expected 3, got %d", got)
	}
	if got := reg.ToolCount("missing"); got != 0 {
		t.Errorf("expected 0 for unknown server, got %d", got)
	}
}

func TestToolCount_disabledNotCounted(t *testing.T) {
	reg := registry.New()
	perm := &config.PermissionsConfig{Tools: map[string]config.Permission{"secret": "disabled"}}
	reg.AddServer(serverParams("ci", defs("enabled", "secret"), perm))

	if got := reg.ToolCount("ci"); got != 1 {
		t.Errorf("expected 1 (disabled excluded), got %d", got)
	}
}

func TestDisabledMatchIsCaseInsensitive(t *testing.T) {
	reg := registry.New()
	perm := &config.PermissionsConfig{Tools: map[string]config.Permission{"AdminTool": "disabled"}}
	reg.AddServer(serverParams("srv", defs("admintool"), perm))

	all := reg.AllFull()
	for _, e := range all {
		if e.FullName == "srv.admintool" {
			t.Error("case-insensitive match failed: tool should be disabled")
		}
	}
}

func TestAddServer_afterRemove_noStaleEntries(t *testing.T) {
	reg := registry.New()
	reg.AddServer(serverParams("myserver", defs("toolA", "toolB"), nil))
	reg.RemoveServer("myserver")
	reg.AddServer(serverParams("myserver", defs("toolA"), nil))

	t.Run("toolA is found", func(t *testing.T) {
		if _, err := reg.Lookup("myserver.toolA"); err != nil {
			t.Errorf("toolA should be found after re-add: %v", err)
		}
	})

	t.Run("toolB is not found", func(t *testing.T) {
		if _, err := reg.Lookup("myserver.toolB"); err == nil {
			t.Error("toolB should not exist after re-add with fewer tools")
		}
	})
}

func TestBuildEntry_annotationsThreaded(t *testing.T) {
	raw := json.RawMessage(`{"readOnlyHint":true,"destructiveHint":false}`)
	reg := registry.New()
	reg.AddServer(registry.ServerParams{
		Name: "svc",
		Defs: []transport.ToolDefinition{
			{Name: "get_data", Description: "desc", InputSchema: json.RawMessage(`{}`), Annotations: raw},
		},
		Perm: nil,
	})

	e, err := reg.Lookup("svc.get_data")
	if err != nil {
		t.Fatal(err)
	}
	if string(e.Def.Annotations) != string(raw) {
		t.Errorf("annotations not threaded through buildEntry: got %s, want %s", e.Def.Annotations, raw)
	}
}
