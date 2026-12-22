//go:build test

package server_test

import (
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/server"
	"github.com/getfusi/mini/internal/transport"
)

func TestCallOnDisabledToolIsNotFound(t *testing.T) {
	srv := newTestServer(t, server.Params{})
	perm := &config.PermissionsConfig{Tools: map[string]config.Permission{"secret": "disabled"}}
	addEdgeConn(
		addConnectionParams{
			T:          t,
			Server:     srv,
			Config:     config.ServerConfig{Name: "svc", Permissions: perm},
			Connection: fakeConn("secret", "enabled"),
		},
	)

	resp := serve(t, srv, callTool("svc__secret", map[string]any{}))
	requireRPCError(
		requireRPCErrorParams{T: t, Resp: resp, WantCode: transport.CodeInvalidParams, WantSubstr: "not found"},
	)
}

func TestDisabledToolIsNotListed(t *testing.T) {
	srv := newTestServer(t, server.Params{})
	perm := &config.PermissionsConfig{Tools: map[string]config.Permission{"secret": "disabled"}}
	addEdgeConn(
		addConnectionParams{
			T:          t,
			Server:     srv,
			Config:     config.ServerConfig{Name: "svc", Permissions: perm},
			Connection: fakeConn("secret", "enabled"),
		},
	)

	resp := serve(t, srv, rpc("tools/list", nil))
	text := toolListJSON(t, resp)
	if strings.Contains(text, "secret") {
		t.Errorf("disabled tool should not appear in tools/list, got: %s", text)
	}
	if !strings.Contains(text, "enabled") {
		t.Errorf("enabled tool should appear in tools/list, got: %s", text)
	}
}

func TestAllowListShowsOnlyListedToolsAndRefusesCallsToTheRest(t *testing.T) {
	srv := newTestServer(t, server.Params{})
	perm := &config.PermissionsConfig{NewTools: "disabled", Tools: map[string]config.Permission{"Listed": "enabled"}}
	addEdgeConn(
		addConnectionParams{
			T:          t,
			Server:     srv,
			Config:     config.ServerConfig{Name: "svc", Permissions: perm},
			Connection: fakeConn("listed", "added_later"),
		},
	)

	text := toolListJSON(t, serve(t, srv, rpc("tools/list", nil)))
	if strings.Contains(text, "added_later") || !strings.Contains(text, "svc__listed") {
		t.Errorf("tools/list under new_tools: disabled = %s, want only svc__listed", text)
	}
	resp := serve(t, srv, callTool("svc__added_later", map[string]any{}))
	requireRPCError(
		requireRPCErrorParams{T: t, Resp: resp, WantCode: transport.CodeInvalidParams, WantSubstr: "not found"},
	)
}
