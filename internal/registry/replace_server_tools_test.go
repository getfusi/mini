package registry_test

import (
	"encoding/json"
	"runtime"
	"slices"
	"sync"
	"testing"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/registry"
)

func TestReplaceServer_removesStaleDisabledTools(t *testing.T) {
	reg := registry.New()
	reg.AddServer(registry.ServerParams{
		Name: "svc",
		Defs: defs("enabled", "secret"),
		Perm: &config.PermissionsConfig{Tools: map[string]config.Permission{"secret": "disabled"}},
	})
	reg.AddServer(registry.ServerParams{Name: "other", Defs: defs("untouched")})
	if len(reg.ServerTools("svc")) != 2 {
		t.Fatal("disabled tool was not registered before replacement")
	}

	reg.ReplaceServer(registry.ServerParams{Name: "svc", Defs: defs("enabled")})

	if names := fullNames(reg.ServerTools("svc")); !slices.Equal(names, []string{"svc.enabled"}) {
		t.Fatalf("ServerTools = %v after the disabled tool was removed, want only svc.enabled", names)
	}
	if names := fullNames(reg.AllFull()); !slices.Equal(names, []string{"other.untouched", "svc.enabled"}) {
		t.Fatalf("AllFull = %v", names)
	}
	if _, err := reg.Lookup("other.untouched"); err != nil {
		t.Fatalf("other server entry was removed: %v", err)
	}
}

func TestReplaceServer_replacesAliases(t *testing.T) {
	reg := registry.New()
	reg.AddServer(registry.ServerParams{
		Name:            "svc",
		Defs:            defs("real_tool"),
		AliasByToolName: map[string]string{"real_tool": "old_alias"},
	})
	if _, err := reg.Lookup("svc.old_alias"); err != nil {
		t.Fatalf("old alias was not registered before replacement: %v", err)
	}

	reg.ReplaceServer(registry.ServerParams{
		Name:            "svc",
		Defs:            defs("real_tool"),
		AliasByToolName: map[string]string{"real_tool": "new_alias"},
	})

	if _, err := reg.Lookup("svc.old_alias"); err == nil {
		t.Fatal("old alias remained after replacement")
	}
	entry, err := reg.Lookup("svc.new_alias")
	if err != nil {
		t.Fatalf("new alias was not registered: %v", err)
	}
	if entry.ToolName.UpstreamName != "real_tool" {
		t.Fatalf("new alias routes to %q, want real_tool", entry.ToolName.UpstreamName)
	}
}

func TestReplaceServer_readersSeeOnlyCompleteCatalogs(t *testing.T) {
	reg := registry.New()
	reg.AddServer(registry.ServerParams{Name: "svc", Defs: defs("old")})

	wantOld := []string{"svc.old"}
	wantNew := []string{"svc.new"}
	errs := make(chan []string, 1)
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				names := fullNames(reg.AllFull())
				if slices.Equal(names, wantOld) || slices.Equal(names, wantNew) {
					runtime.Gosched()
					continue
				}
				select {
				case errs <- names:
				default:
				}
				return
			}
		}()
	}

	for i := 0; i < 100; i++ {
		reg.ReplaceServer(registry.ServerParams{Name: "svc", Defs: defs("new")})
		reg.ReplaceServer(registry.ServerParams{Name: "svc", Defs: defs("old")})
	}
	reg.ReplaceServer(registry.ServerParams{Name: "svc", Defs: defs("new")})
	close(stop)
	wg.Wait()

	select {
	case names := <-errs:
		t.Fatalf("observed partial catalog: %v", names)
	default:
	}
}

func fullNames(entries []*registry.ToolEntry) []string {
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.FullName
	}
	return names
}

func TestReplaceServer_reportsAListChangeOnlyForWhatAgentsSee(t *testing.T) {
	disableSecret := &config.PermissionsConfig{Tools: map[string]config.Permission{"secret": "disabled"}}
	listed := registry.ServerParams{Name: "svc", Defs: defs("ping", "secret"), Perm: disableSecret}
	replaceWithEdited := func(edit func(p *registry.ServerParams)) func(*registry.Registry) {
		return func(reg *registry.Registry) {
			p := listed
			p.Defs = slices.Clone(listed.Defs)
			edit(&p)
			reg.ReplaceServer(p)
		}
	}
	cases := map[string]struct {
		change func(*registry.Registry)
		want   bool
	}{
		"the same definitions": {change: replaceWithEdited(func(*registry.ServerParams) {}), want: false},
		"an alias": {change: replaceWithEdited(func(p *registry.ServerParams) {
			p.AliasByToolName = map[string]string{"ping": "check"}
		}), want: true},
		"a description": {
			change: replaceWithEdited(func(p *registry.ServerParams) { p.Defs[0].Description = "new" }),
			want:   true,
		},
		"an annotation": {change: replaceWithEdited(func(p *registry.ServerParams) {
			p.Defs[0].Annotations = json.RawMessage(`{"readOnlyHint":true}`)
		}), want: true},
		"only the order": {
			change: func(reg *registry.Registry) {
				reg.ReplaceServer(registry.ServerParams{Name: "svc", Defs: defs("ping", "pong")})
				reg.ConsumeListingChange()
				reg.ReplaceServer(registry.ServerParams{Name: "svc", Defs: defs("pong", "ping")})
			},
			want: true,
		},
		"a disabled tool's definition": {change: replaceWithEdited(func(p *registry.ServerParams) {
			p.Defs[1].Description = "new"
		}), want: false},
		"a tool becoming disabled": {change: replaceWithEdited(func(p *registry.ServerParams) {
			p.Perm = &config.PermissionsConfig{
				Tools: map[string]config.Permission{"ping": "disabled", "secret": "disabled"},
			}
		}), want: true},
		"removing a server with listed tools": {
			change: func(reg *registry.Registry) { reg.RemoveServer("svc") },
			want:   true,
		},
		"adding a server": {change: func(reg *registry.Registry) {
			reg.AddServer(registry.ServerParams{Name: "other", Defs: defs("pong")})
		}, want: true},
		"adding a server with no listed tools": {change: func(reg *registry.Registry) {
			disablePong := &config.PermissionsConfig{Tools: map[string]config.Permission{"pong": "disabled"}}
			reg.AddServer(registry.ServerParams{Name: "other", Defs: defs("pong"), Perm: disablePong})
		}, want: false},
		"removing an unknown server": {
			change: func(reg *registry.Registry) { reg.RemoveServer("other") },
			want:   false,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			reg := registry.New()
			reg.ReplaceServer(listed)
			reg.ConsumeListingChange()

			tc.change(reg)

			if got := reg.ConsumeListingChange(); got != tc.want {
				t.Errorf("ConsumeListingChange after %s = %v, want %v", name, got, tc.want)
			}
			if reg.ConsumeListingChange() {
				t.Error("a second ConsumeListingChange reported the same change again")
			}
		})
	}
}
