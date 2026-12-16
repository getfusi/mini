package config_test

import (
	"strings"
	"testing"
	"time"

	"github.com/getfusi/mini/internal/config"
)

func TestParseTimeoutSpec(t *testing.T) {
	tests := []struct {
		name        string
		spec        string
		def         time.Duration
		wantD       time.Duration
		wantEnabled bool
		wantErr     bool
	}{
		{name: "empty uses default", spec: "", def: 10 * time.Second, wantD: 10 * time.Second, wantEnabled: true},
		{name: "zero disables", spec: "0", def: 10 * time.Second, wantEnabled: false},
		{name: "explicit duration", spec: "3s", def: 10 * time.Second, wantD: 3 * time.Second, wantEnabled: true},
		{name: "unparseable is rejected", spec: "nonsense", def: 10 * time.Second, wantErr: true},
		{name: "negative is rejected", spec: "-1s", def: 10 * time.Second, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ts, err := config.ParseTimeoutSpec(tc.spec, tc.def)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for spec %q", tc.spec)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if ts.Enabled != tc.wantEnabled {
				t.Fatalf("Enabled = %v, want %v", ts.Enabled, tc.wantEnabled)
			}
			if tc.wantEnabled && ts.Duration != tc.wantD {
				t.Fatalf("Duration = %v, want %v", ts.Duration, tc.wantD)
			}
		})
	}
}

func TestToolCallLimit(t *testing.T) {
	tests := map[string]struct {
		spec        string
		wantLimit   time.Duration
		wantBounded bool
	}{
		"unset gives 55s":  {spec: "", wantLimit: 55 * time.Second, wantBounded: true},
		"a value applies":  {spec: "5m", wantLimit: 5 * time.Minute, wantBounded: true},
		"0 means no limit": {spec: "0", wantBounded: false},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			limit, bounded := config.ServerConfig{ToolTimeout: tc.spec}.ToolCallLimit()
			if bounded != tc.wantBounded || (bounded && limit != tc.wantLimit) {
				t.Errorf("tool_timeout %q: limit %v, bounded %v; want %v, %v", tc.spec, limit, bounded,
					tc.wantLimit, tc.wantBounded)
			}
		})
	}
}

func TestServerFile_httpClientTimeoutMustNotCutCallsShort(t *testing.T) {
	const path = "/cfg/servers/svc.yaml"
	tests := map[string]struct {
		file    string
		wantErr string
	}{
		"shorter than tool_timeout": {
			file:    "url: https://x.test\ntool_timeout: 5m\nhttp_client_timeout: 60s\n",
			wantErr: "invalid http_client_timeout in " + path + ": 60s is shorter than tool_timeout (5m), so calls would be cut off early",
		},
		"shorter than the default tool_timeout": {
			file:    "url: https://x.test\nhttp_client_timeout: 30s\n",
			wantErr: "invalid http_client_timeout in " + path + ": 30s is shorter than tool_timeout (55s, the default)",
		},
		"unparseable": {
			file:    "url: https://x.test\nhttp_client_timeout: soon\n",
			wantErr: "invalid http_client_timeout",
		},
		"at least tool_timeout":      {file: "url: https://x.test\ntool_timeout: 5m\nhttp_client_timeout: 5m\n"},
		"0 with a long tool_timeout": {file: "url: https://x.test\ntool_timeout: 5m\nhttp_client_timeout: \"0\"\n"},
		"set with no tool limit": {
			file: "url: https://x.test\ntool_timeout: \"0\"\nhttp_client_timeout: 10s\n",
		},
		"unset with a long tool_timeout":        {file: "url: https://x.test\ntool_timeout: 5m\n"},
		"a command server, which sends no HTTP": {file: "command: srv\nhttp_client_timeout: 10s\n"},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			err := config.ValidateServerFile(path, []byte(tc.file))
			if tc.wantErr == "" && err != nil {
				t.Fatalf("file refused: %v", err)
			}
			if tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("error = %v, want one containing %q", err, tc.wantErr)
			}
		})
	}
}
