package auth

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"syscall"

	"github.com/getfusi/mini/internal/config"
)

func configuredCallbackAddr(ac *config.AuthConfig) string {
	return net.JoinHostPort("localhost", strconv.Itoa(ResolvedCallbackPort(ac)))
}

var callbackListenAddr = configuredCallbackAddr

func callbackListenPort(ac *config.AuthConfig) int {
	_, port, err := net.SplitHostPort(callbackListenAddr(ac))
	if err != nil {
		return ResolvedCallbackPort(ac)
	}
	number, err := strconv.Atoi(port)
	if err != nil {
		return ResolvedCallbackPort(ac)
	}
	return number
}

// listenCallback binds every loopback address the redirect URI's "localhost" can name. Go alone would bind only
// 127.0.0.1, and a browser that tries [::1] first would hand the code to any other app holding the port there.
func listenCallback(ctx context.Context, ac *config.AuthConfig) ([]net.Listener, error) {
	addr := callbackListenAddr(ac)
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("listen for oauth callback on %s: %w", addr, err)
	}
	if host != "localhost" {
		listener, err := listenLoopback(ctx, addr)
		if err != nil {
			return nil, err
		}
		return []net.Listener{listener}, nil
	}
	return listenBothLoopbacks(ctx, port)
}

func listenBothLoopbacks(ctx context.Context, port string) ([]net.Listener, error) {
	ipv4, err := listenLoopback(ctx, net.JoinHostPort("127.0.0.1", port))
	if err != nil {
		return nil, err
	}
	tcpAddr, ok := ipv4.Addr().(*net.TCPAddr)
	if !ok {
		ipv4.Close() //nolint:errcheck // the address-type error is what the caller needs
		return nil, fmt.Errorf("oauth callback listener has unexpected address type %T", ipv4.Addr())
	}
	// The redirect URI names one port, so [::1] must take the one 127.0.0.1 got.
	ipv6, err := listenLoopback(ctx, net.JoinHostPort("::1", strconv.Itoa(tcpAddr.Port)))
	switch {
	case err == nil:
		return []net.Listener{ipv4, ipv6}, nil
	case errors.Is(err, syscall.EADDRINUSE):
		ipv4.Close() //nolint:errcheck // the port-in-use error is what the caller needs
		return nil, err
	default:
		// A host without IPv6 has no [::1] for a browser to try.
		return []net.Listener{ipv4}, nil
	}
}

func listenLoopback(ctx context.Context, addr string) (net.Listener, error) {
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("listen for oauth callback on %s: %w", addr, err)
	}
	return listener, nil
}

func closeListeners(listeners []net.Listener) {
	for _, listener := range listeners {
		listener.Close() //nolint:errcheck // cleanup after a failure the caller reports
	}
}
