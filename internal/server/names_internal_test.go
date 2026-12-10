//go:build test

package server

import (
	"testing"

	"github.com/getfusi/mini/internal/auth/provider"
	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/transport"
)

func TestRemoveServerFromAgent_nameInAnotherCase_forgetsTheSavedNamesProvider(t *testing.T) {
	srv := newInstallTestServer(t)
	err := srv.AddConnection(t.Context(), config.ServerConfig{Name: "github"}, &transport.FakeConnection{})
	if err != nil {
		t.Fatal(err)
	}
	params := provider.Params{
		AuthConfig: &config.AuthConfig{
			Type:     config.AuthTypeOAuth2,
			ClientID: "c",
			TokenURL: "http://127.0.0.1:1/token",
		},
		ConfigDir:  srv.configDir,
		ServerName: "github",
		ServerURL:  "http://127.0.0.1:1/mcp",
		Clock:      clock.NewFake(),
	}
	before, err := srv.providerRegistry.GetOrCreate(params)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := srv.removeServerFromAgent("GitHub"); err != nil {
		t.Fatal(err)
	}

	if after, err := srv.providerRegistry.GetOrCreate(params); err != nil || after == before {
		t.Errorf("GetOrCreate(github) after remove_server(GitHub) = the old provider (%v), want it forgotten", err)
	}
}
