//go:build test

package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/invoke"
	"github.com/getfusi/mini/internal/testutil"
)

func TestDaemonCandidate_preservesIndependentExecutionAndTrust(t *testing.T) {
	for _, p := range []daemonConnectParams{
		{direct: true},
		{DialParams: invoke.DialParams{Server: config.ServerConfig{SessionMode: config.SessionModePerSession}}},
		{DialParams: invoke.DialParams{Server: config.ServerConfig{Enabled: new(false)}}},
		{DialParams: invoke.DialParams{Server: config.ServerConfig{UnsetEnv: errors.New("missing"), AgentAdded: true}}},
		{},
	} {
		p.Config = config.DefaultConfig()
		p.ConfigDir = testutil.ShortTempDir(t)
		if conn, err := connectThroughDaemon(t.Context(), p); conn != nil || err != nil {
			t.Fatalf("independent connection = %v, %v", conn, err)
		}
	}
	p := daemonConnectParams{
		DialParams: invoke.DialParams{
			Config:    config.DefaultConfig(),
			Server:    config.ServerConfig{AgentAdded: true},
			ConfigDir: testutil.ShortTempDir(t),
		},
	}
	if _, err := connectThroughDaemon(t.Context(), p); !errors.Is(err, invoke.ErrAgentCommandNotAllowed) {
		t.Fatal("revoked command permission", err)
	}
}

func TestListDirectRequiresServer(t *testing.T) {
	err := runList(listParams{Direct: true}, nil)
	if err == nil || !strings.Contains(err.Error(), "--direct requires a server name") {
		t.Fatalf("missing server error = %v", err)
	}
}
