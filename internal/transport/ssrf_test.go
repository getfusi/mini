package transport

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/testutil"
)

var validateURLCases = []struct {
	name    string
	url     string
	wantErr bool
}{
	{"accepts public https", "https://mcp.example.com/api", false},
	{"accepts public http", "http://mcp.example.com/api", false},
	{"rejects non-http scheme", "ftp://mcp.example.com", true},
	{"rejects localhost", "http://localhost:8080", true},
	{"rejects localhost with a trailing dot, in capitals", "http://LOCALHOST.:8080", true},
	{"rejects loopback IP with a trailing dot", "http://127.0.0.1.", true},
	{"rejects subdomain of localhost", "http://evil.localhost:8080", true},
	{"rejects .local hostname", "http://internal.local", true},
	{"rejects .internal hostname", "http://db.internal", true},
	{"rejects loopback IP", "http://127.0.0.1:8080", true},
	{"rejects 127.x.x.x range", "http://127.1.2.3", true},
	{"rejects private 10.x.x.x", "http://10.0.0.1", true},
	{"rejects private 192.168.x.x", "http://192.168.1.1", true},
	{"rejects 172.16-31.x.x", "http://172.16.0.1", true},
	{"rejects link-local 169.254.x.x", "http://169.254.169.254", true},
	{"rejects IPv6 loopback", "http://[::1]:8080", true},
	{"rejects IPv4-in-IPv6 loopback", "http://[::ffff:127.0.0.1]", true},
	{"rejects unspecified IPv6", "http://[::]", true},
	{"rejects IPv6 multicast", "http://[ff02::1]", true},
	{"rejects IPv4 multicast", "http://224.0.0.1", true},
	{"rejects benchmarking 198.18.x", "http://198.18.0.1", true},
	{"rejects reserved 240.x", "http://240.0.0.1", true},
	{"rejects NAT64 loopback", "http://[64:ff9b::7f00:1]", true},
	{"rejects NAT64 private 10.x", "http://[64:ff9b::a00:1]", true},
	{"accepts NAT64 public", "http://[64:ff9b::808:808]", false},
	{"rejects a loopback IP in fullwidth digits", "http://\uff11\uff12\uff17.0.0.1", true},
	{"accepts a non-ASCII hostname", "https://b\u00fccher.example/mcp", false},
	{"rejects malformed URL", ":not-a-url", true},
}

func TestValidateURL(t *testing.T) {
	for _, tc := range validateURLCases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateURL(tc.url)
			if tc.wantErr && err == nil {
				t.Errorf("expected error for %q", tc.url)
			}
			if !tc.wantErr && err != nil {
				t.Errorf("unexpected error for %q: %v", tc.url, err)
			}
		})
	}
}

func TestSSRFPolicyDialContext_BlocksPrivateIPs(t *testing.T) {
	cases := []struct {
		name string
		addr string
	}{
		{"loopback", "127.0.0.1:80"},
		{"private 10.x", "10.0.0.1:80"},
		{"link-local IMDS", "169.254.169.254:80"},
		{"private 192.168.x", "192.168.1.1:80"},
		{"NAT64 embedded loopback", "[64:ff9b::7f00:1]:80"},
		{"unspecified IPv6", "[::]:80"},
		{"benchmarking 198.18.x", "198.18.0.1:80"},
		{"reserved 240.x", "240.0.0.1:80"},
	}
	d := (SSRFPolicy{}).DialContext()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := d(t.Context(), "tcp", tc.addr)
			testutil.ErrorContains(t, err, "blocked")
		})
	}
}

func TestSSRFPolicyDialContext_HostnameResolvingToLoopback_Blocked(t *testing.T) {
	d := (SSRFPolicy{}).DialContext()
	_, err := d(t.Context(), "tcp", "localhost:80")
	if err == nil {
		t.Fatal("expected localhost to be blocked after DNS resolution")
	}
	if !strings.Contains(err.Error(), "blocked") && !strings.Contains(err.Error(), "private") {
		t.Errorf("unexpected error message for localhost: %v", err)
	}
}

func TestDialedHost_isTheHostNetHTTPConnectsTo(t *testing.T) {
	for name, tc := range map[string]struct{ url, want string }{
		"non-ASCII letters":              {"https://b\u00fccher.example/mcp", "xn--bcher-kva.example"},
		"non-ASCII capitals":             {"https://B\u00dcCHER.example/mcp", "xn--bcher-kva.example"},
		"percent-encoded":                {"https://b%C3%BCcher.example/mcp", "xn--bcher-kva.example"},
		"already in its xn-- form":       {"https://XN--Bcher-kva.example/mcp", "xn--bcher-kva.example"},
		"a dotted capital I":             {"https://mcp.l\u0130near.app/mcp", "mcp.xn--linear-qyd.app"},
		"a percent-encoded dotted I":     {"https://mcp.l%C4%B0near.app/mcp", "mcp.xn--linear-qyd.app"},
		"a Kelvin sign, which means k":   {"https://mcp.slac\u212a.com/mcp", "mcp.slack.com"},
		"ASCII capitals":                 {"https://MCP.Linear.App/mcp", "mcp.linear.app"},
		"an IPv6 address and port":       {"http://[2001:DB8::1]:8080/mcp", "2001:db8::1"},
		"localhost and port":             {"http://localhost:8080/mcp", "localhost"},
		"letters that can't be a domain": {"https://\u0378.linear.app/mcp", ""},
	} {
		t.Run(name, func(t *testing.T) {
			u, err := url.Parse(tc.url)
			if err != nil {
				t.Fatal(err)
			}
			if got := DialedHost(u); got != tc.want {
				t.Errorf("DialedHost = %q, want %q", got, tc.want)
			}
			if dialed := hostNetHTTPDials(t, tc.url); tc.want != "" && dialed != tc.want {
				t.Errorf("net/http dials %q, want %q", dialed, tc.want)
			}
		})
	}
}

func hostNetHTTPDials(t *testing.T, rawURL string) string {
	t.Helper()
	var dialed string
	client := http.Client{Transport: &http.Transport{
		DialContext: func(_ context.Context, _, address string) (net.Conn, error) {
			dialed = address
			return nil, errors.New("not connecting")
		},
	}}
	if resp, err := client.Get(rawURL); err == nil {
		resp.Body.Close()
		t.Fatal("the request connected")
	}
	host, _, err := net.SplitHostPort(dialed)
	if err != nil {
		t.Fatalf("dialed %q: %v", dialed, err)
	}
	return strings.ToLower(host)
}
