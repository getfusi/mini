//go:build test

package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"syscall"
	"testing"

	"github.com/getfusi/mini/internal/transport"
)

// net/http masks the password as *** but keeps the query, so both forms are covered.
func credentialedCallError() error {
	return fmt.Errorf("call search: %w", &url.Error{
		Op:  "Post",
		URL: "http://demo:***@127.0.0.1:1/mcp?api_key=SECRETKEY",
		Err: errors.New("connection refused"),
	})
}

func assertNoCredentials(t *testing.T, where, got string) {
	t.Helper()
	if strings.Contains(got, "SECRETKEY") || strings.Contains(got, "demo:") ||
		!strings.Contains(got, "http://127.0.0.1:1/mcp") {
		t.Errorf("%s = %q, want the URL's scheme, host and path with no query or userinfo", where, got)
	}
}

func TestProxyToolFailure_aURLWithCredentials_reachesTheAgentWithoutThem(t *testing.T) {
	result, err := proxyToolFailure(proxyCallParams{}, nil, credentialedCallError())
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}

	assertNoCredentials(t, "tool error", string(body))
}

func TestStatusErrorText_failuresBeforeAnyReply(t *testing.T) {
	refused := &transport.ConnectionError{Err: &url.Error{
		Op: "Post", URL: "http://127.0.0.1:1/mcp?api_key=SECRETKEY", Err: syscall.ECONNREFUSED,
	}}
	for want, err := range map[string]error{
		"the server refused the connection": refused,
		"the call was cancelled":            context.Canceled,
	} {
		if got := (&upstreamServer{}).statusErrorText(err); got != want {
			t.Errorf("status text for %v = %q, want %q", err, got, want)
		}
	}
}
