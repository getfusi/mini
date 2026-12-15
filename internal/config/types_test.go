package config_test

import (
	"testing"

	"github.com/getfusi/mini/internal/config"
)

func TestDefaultConfig_hasExpectedValues(t *testing.T) {
	cfg := config.DefaultConfig()
	assertDefaultConfigFields(t, cfg)
}

func assertDefaultConfigFields(t *testing.T, cfg *config.Config) {
	t.Helper()
	checks := []struct {
		name string
		got  any
		want any
	}{
		{"DefaultStringLimit", cfg.DefaultStringLimit, 2000},
		{"LogLevel", cfg.LogLevel, "info"},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("%s: expected %v, got %v", c.name, c.want, c.got)
		}
	}
	if len(cfg.ContentFields) == 0 {
		t.Error("expected non-empty default content fields")
	}
}

func TestServerConfig_IsEnabled(t *testing.T) {
	enabled := true
	disabled := false
	tests := []struct {
		name string
		sc   config.ServerConfig
		want bool
	}{
		{"nil enabled field defaults to true", config.ServerConfig{}, true},
		{"explicit true", config.ServerConfig{Enabled: &enabled}, true},
		{"explicit false", config.ServerConfig{Enabled: &disabled}, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.sc.IsEnabled(); got != tc.want {
				t.Errorf("IsEnabled() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestProjectionForTool(t *testing.T) {
	exact := &config.ProjectionConfig{}
	wildcard := &config.ProjectionConfig{}

	t.Run("nil projections", func(t *testing.T) {
		if config.ProjectionForTool(nil, "tool") != nil {
			t.Error("expected nil")
		}
	})
	t.Run("exact match", func(t *testing.T) {
		rules := map[string]*config.ProjectionConfig{"tool": exact}
		if config.ProjectionForTool(rules, "tool") != exact {
			t.Error("expected exact match")
		}
	})
	t.Run("wildcard fallback", func(t *testing.T) {
		rules := map[string]*config.ProjectionConfig{"*": wildcard}
		if config.ProjectionForTool(rules, "other") != wildcard {
			t.Error("expected wildcard")
		}
	})
	t.Run("exact wins over wildcard", func(t *testing.T) {
		rules := map[string]*config.ProjectionConfig{
			"tool": exact,
			"*":    wildcard,
		}
		if config.ProjectionForTool(rules, "tool") != exact {
			t.Error("expected exact to win")
		}
	})
	t.Run("no match returns nil", func(t *testing.T) {
		rules := map[string]*config.ProjectionConfig{"other": exact}
		if config.ProjectionForTool(rules, "tool") != nil {
			t.Error("expected nil")
		}
	})
}
