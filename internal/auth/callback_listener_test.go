//go:build test

package auth_test

import (
	"context"
	"errors"
	"net"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/getfusi/mini/internal/auth"
	"github.com/getfusi/mini/internal/auth/authtest"
	"github.com/getfusi/mini/internal/config"
)

func TestBeginLogin_aBrowserTryingIPv6LoopbackFirstReachesTheCallback(t *testing.T) {
	requireIPv6Loopback(t).Close() //nolint:errcheck // only probing, so the login's random port can't collide with it
	auth.UseCallbackListenAddr("localhost:0")
	t.Cleanup(auth.UseEphemeralCallbackPort)
	mock := authtest.NewTokenServer(t)
	sc := config.ServerConfig{Name: "synthetic", URL: mock.Srv.URL + "/mcp", Auth: mock.AuthConfig()}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	login, err := auth.BeginLogin(ctx, sc, beginLoginParams(t))
	if err != nil {
		t.Fatalf("BeginLogin: %v", err)
	}
	defer login.Close() //nolint:errcheck

	callback, err := url.Parse(authtest.CallbackURL(t, login.AuthURL(), "test-auth-code"))
	if err != nil {
		t.Fatal(err)
	}
	callback.Host = net.JoinHostPort("::1", callback.Port())
	go authtest.DeliverCallback(callback.String())
	got, err := login.Wait(ctx)

	if err != nil || got.Token.AccessToken != "test-access-token" {
		t.Fatalf("Wait after a callback to [::1] = %v, %v; want the login to finish", got, err)
	}
}

func TestBeginLogin_anotherAppOnTheIPv6LoopbackPortIsReportedAsTaken(t *testing.T) {
	held := requireIPv6Loopback(t)
	port := held.Addr().(*net.TCPAddr).Port
	auth.UseCallbackListenAddr(net.JoinHostPort("localhost", strconv.Itoa(port)))
	t.Cleanup(auth.UseEphemeralCallbackPort)
	sc := config.ServerConfig{
		Name: "synthetic", URL: "http://127.0.0.1:1/mcp", Auth: &config.AuthConfig{Type: config.AuthTypeOAuth2},
	}

	_, err := auth.BeginLogin(context.Background(), sc, beginLoginParams(t))

	if taken := (*auth.CallbackPortTakenError)(nil); !errors.As(err, &taken) {
		t.Fatalf("BeginLogin with [::1]:%d held = %v, want the port-taken error, not a login that hangs", port, err)
	}
	ipv4, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		t.Fatalf("127.0.0.1:%d still bound after the refused login: %v", port, err)
	}
	ipv4.Close() //nolint:errcheck
}

func requireIPv6Loopback(t *testing.T) net.Listener {
	t.Helper()
	listener, err := net.Listen("tcp", "[::1]:0")
	if err != nil {
		t.Skipf("no IPv6 loopback on this host: %v", err)
	}
	t.Cleanup(func() { listener.Close() }) //nolint:errcheck
	return listener
}
