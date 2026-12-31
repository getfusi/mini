package auth

import (
	"fmt"
	"net"
	"net/url"
	"strings"

	"github.com/getfusi/mini/internal/transport"
)

func CanonicalResourceURI(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("parse resource URI: %w", err)
	}
	u.Scheme = strings.ToLower(u.Scheme)
	host := transport.DialedHost(u)
	if (u.Scheme != "http" && u.Scheme != "https") || host == "" {
		return "", fmt.Errorf("resource URI must be an absolute HTTP URL")
	}
	canonicalizeResourceAuthority(u, host)
	// RFC 8707 §2: a resource URI SHOULD NOT carry a query. A server URL's query can hold its API key,
	// and the resource goes to the authorization server and into the login URL mini shows.
	u.RawQuery, u.ForceQuery = "", false
	u.Fragment = ""
	u.RawFragment = ""
	if u.Path == "/" && (u.RawPath == "" || u.RawPath == "/") {
		u.Path, u.RawPath = "", ""
	}
	return u.String(), nil
}

func canonicalizeResourceAuthority(u *url.URL, host string) {
	port := u.Port()
	if (u.Scheme == "https" && port == "443") || (u.Scheme == "http" && port == "80") {
		port = ""
	}
	u.Host = host
	if strings.Contains(host, ":") {
		u.Host = "[" + host + "]"
	}
	if port != "" {
		u.Host = net.JoinHostPort(host, port)
	}
	u.User = nil
}
