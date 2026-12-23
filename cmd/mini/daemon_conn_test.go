//go:build test

package main

import (
	"errors"
	"testing"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/invoke"
	"github.com/getfusi/mini/internal/testutil"
)

func TestDaemonCandidate_preservesIndependentExecutionAndTrust(t *testing.T) {
	for _, p := range []daemonConnectParams{
		{direct: true},
		{sc: config.ServerConfig{SessionMode: config.SessionModePerSession}},
		{sc: config.ServerConfig{Enabled: new(false)}},
		{sc: config.ServerConfig{UnsetEnv: errors.New("missing"), AgentAdded: true}},
		{},
	} {
		p.cfg = config.DefaultConfig()
		p.configDir = testutil.ShortTempDir(t)
		if conn, err := connectThroughDaemon(t.Context(), p); conn != nil || err != nil {
			t.Fatalf("independent connection = %v, %v", conn, err)
		}
	}
	p := daemonConnectParams{
		cfg:       config.DefaultConfig(),
		sc:        config.ServerConfig{AgentAdded: true},
		configDir: testutil.ShortTempDir(t),
	}
	if _, err := connectThroughDaemon(t.Context(), p); !errors.Is(err, invoke.ErrAgentCommandNotAllowed) {
		t.Fatal("revoked command permission", err)
	}
}
