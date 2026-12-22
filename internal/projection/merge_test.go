package projection

import (
	"testing"

	"github.com/getfusi/mini/internal/config"
)

func TestMergeWithDefaultsNilConfigUsesDefaults(t *testing.T) {
	defaults := &Defaults{
		TextLimit:     1000,
		ContentFields: []string{"body", "summary"}, AutoStripThreshold: 500,
	}
	got := mergeWithDefaults(nil, defaults)
	if got.defaultTextLimit != 1000 {
		t.Fatalf("defaultTextLimit = %d, want 1000", got.defaultTextLimit)
	}
	if !got.contentFieldSet["body"] || !got.contentFieldSet["summary"] {
		t.Fatalf("contentFieldSet = %#v, want bundled content fields", got.contentFieldSet)
	}
	if got.autoStripThreshold != 500 {
		t.Fatalf("autoStripThreshold = %d, want 500", got.autoStripThreshold)
	}
}

func TestDefaultsFrom(t *testing.T) {
	cfg := &config.Config{
		DefaultTextLimit:   100,
		ContentFields:      []string{"body", "text"},
		AutoStripThreshold: 200,
	}
	d := DefaultsFrom(cfg)
	if d.TextLimit != 100 {
		t.Errorf("TextLimit = %d, want 100", d.TextLimit)
	}
	if len(d.ContentFields) != 2 || d.ContentFields[0] != "body" {
		t.Errorf("ContentFields = %v, want [body text]", d.ContentFields)
	}
	if d.AutoStripThreshold != 200 {
		t.Errorf("AutoStripThreshold = %d, want 200", d.AutoStripThreshold)
	}
}

func TestMergeWithDefaultsStripMarkupWithoutSlim(t *testing.T) {
	defaults := &Defaults{TextLimit: 1000}
	cfg := &config.ProjectionConfig{StripMarkup: true}

	got := mergeWithDefaults(cfg, defaults)

	if !got.stripContent {
		t.Fatal("expected stripContent override to enable stripping")
	}
	if got.defaultTextLimit != 1000 {
		t.Fatalf("defaultTextLimit = %d, want defaults preserved", got.defaultTextLimit)
	}
}
