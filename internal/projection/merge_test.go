package projection

import (
	"testing"

	"github.com/getfusi/mini/internal/config"
)

func TestMergeWithDefaultsNilConfigUsesDefaults(t *testing.T) {
	defaults := &Defaults{
		TextLimit:    1000,
		DocTextLimit: 5000,
	}
	got := mergeWithDefaults(nil, defaults)
	if got.defaultTextLimit != 1000 {
		t.Fatalf("defaultTextLimit = %d, want 1000", got.defaultTextLimit)
	}
	if got.docTextLimit != 5000 {
		t.Fatalf("docTextLimit = %d, want 5000", got.docTextLimit)
	}
}

func TestDefaultsFrom(t *testing.T) {
	cfg := &config.Config{
		DefaultTextLimit: 100,
		DocTextLimit:     200,
	}
	d := DefaultsFrom(cfg)
	if d.TextLimit != 100 {
		t.Errorf("TextLimit = %d, want 100", d.TextLimit)
	}
	if d.DocTextLimit != 200 {
		t.Errorf("DocTextLimit = %d, want 200", d.DocTextLimit)
	}
}

func TestMergeWithDefaultsKeepsTheDefaultsARuleDoesNotSet(t *testing.T) {
	defaults := &Defaults{TextLimit: 1000}
	cfg := &config.ProjectionConfig{ListLimits: map[string]int{"default": 5}}

	got := mergeWithDefaults(cfg, defaults)

	if got.defaultListLimit != 5 {
		t.Fatalf("defaultListLimit = %d, want the rule's 5", got.defaultListLimit)
	}
	if got.defaultTextLimit != 1000 {
		t.Fatalf("defaultTextLimit = %d, want defaults preserved", got.defaultTextLimit)
	}
}
