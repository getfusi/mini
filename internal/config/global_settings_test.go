package config_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
	"github.com/getfusi/mini/internal/testutil"
)

func TestLoadLiteralDefaultTextLimit(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, filepath.Join(dir, "config.yaml"), "default_text_limit: 50\n")
	got, err := config.LoadMain(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got.DefaultTextLimit != 50 {
		t.Fatalf("default_text_limit = %d, want 50 from user YAML", got.DefaultTextLimit)
	}
}

func TestLoadContentFieldsDistinguishesEmptyFromOmitted(t *testing.T) {
	for _, tc := range []struct {
		name, yaml string
		want       int
	}{
		{"explicit empty", "content_fields: []\n", 0},
		{"omitted", "{}\n", len(config.DefaultContentFields)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			testutil.WriteFile(t, filepath.Join(dir, "config.yaml"), tc.yaml)
			got, err := config.LoadMain(dir)
			if err != nil {
				t.Fatal(err)
			}
			if len(got.ContentFields) != tc.want {
				t.Fatalf("content_fields = %v, want %d fields", got.ContentFields, tc.want)
			}
		})
	}
}

func TestLoadMainRefusesAConfigItCannotLoadInFull(t *testing.T) {
	valid := config.DefaultConfig()
	valid.DisableLoginBrowserOpen = true
	badFormat := config.DefaultConfig()
	badFormat.ResponseFormat = "bogus"
	tests := []struct {
		name    string
		cfg     *config.Config
		rawYAML string
		wantErr string
	}{
		{name: "valid settings load", cfg: valid, rawYAML: "", wantErr: ""},
		{
			name:    "invalid YAML",
			cfg:     nil,
			rawYAML: "bad: [yaml\n",
			wantErr: "config.yaml: mistake on or before line 1; check for a missing or extra quote, comma, ] or }",
		},
		{
			name:    "settings below an indented first one",
			cfg:     nil,
			rawYAML: "  doc_text_limit: 5\ndefault_text_limit: 50\n",
			wantErr: "config.yaml: mini reads only the first part of this file;",
		},
		{name: "invalid response_format", cfg: badFormat, rawYAML: "", wantErr: "response_format"},
		{name: "negative doc_text_limit", cfg: nil, rawYAML: "doc_text_limit: -1\n", wantErr: "doc_text_limit"},
		{
			name:    "a setting mini doesn't know",
			cfg:     nil,
			rawYAML: "log_levl: debug\n",
			wantErr: "unknown setting on line 1;",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if tt.cfg != nil {
				configtest.WriteConfig(t, dir, tt.cfg)
			} else {
				testutil.WriteFile(t, filepath.Join(dir, "config.yaml"), tt.rawYAML)
			}
			cfg, err := config.LoadMain(dir)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) || cfg != nil {
					t.Errorf(
						"LoadMain = (%#v, %v), want (nil, error containing %q) rather than defaults",
						cfg,
						err,
						tt.wantErr,
					)
				}
				return
			}
			if err != nil || cfg == nil || !cfg.DisableLoginBrowserOpen {
				t.Errorf("LoadMain = (%#v, %v), want disable_login_browser_open", cfg, err)
			}
		})
	}
}

func TestLoadMainOrDefaultsKeepsMiniRunningOnABrokenConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	testutil.WriteFile(t, path, "default_text_limit: [oops\n")

	cfg, problem := config.LoadMainOrDefaults(dir)

	if cfg == nil || cfg.DefaultTextLimit != config.DefaultConfig().DefaultTextLimit {
		t.Fatalf("LoadMainOrDefaults config = %#v, want the defaults", cfg)
	}
	if problem == nil || !strings.Contains(problem.Error(), path) ||
		!strings.Contains(problem.Error(), "on or before line 1") {
		t.Fatalf("LoadMainOrDefaults problem = %v, want one naming %s and its line", problem, path)
	}
}

func TestLoadMainOrDefaultsReportsNoProblemForAValidConfig(t *testing.T) {
	dir := t.TempDir()
	want := config.DefaultConfig()
	want.DefaultTextLimit = 123
	configtest.WriteConfig(t, dir, want)

	cfg, problem := config.LoadMainOrDefaults(dir)

	if problem != nil || cfg.DefaultTextLimit != 123 {
		t.Fatalf("LoadMainOrDefaults = (%d, %v), want (123, nil)", cfg.DefaultTextLimit, problem)
	}
}
