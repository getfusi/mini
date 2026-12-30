// Package initcmd holds mini init's logic: what to offer, what to write, and what happened.
// It returns data and never prints; the command presents it.
package initcmd

import (
	"net/url"
	"slices"
	"strings"

	"github.com/getfusi/mini/internal/catalog"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/transport"
)

func GroupByCategory(entries []catalog.Entry) []catalog.Entry {
	firstSeen := make(map[string]int)
	for i, entry := range entries {
		if _, ok := firstSeen[entry.Category]; !ok {
			firstSeen[entry.Category] = i
		}
	}
	return slices.SortedStableFunc(slices.Values(entries), func(a, b catalog.Entry) int {
		return firstSeen[a.Category] - firstSeen[b.Category]
	})
}

// ConfiguredKeys matches a catalog server to a configured one by name or by URL, so a server
// configured under another name isn't offered twice.
type ConfiguredKeys map[string]bool

func NewConfiguredKeys(servers []config.ServerConfig) ConfiguredKeys {
	keys := make(ConfiguredKeys, 2*len(servers))
	for _, server := range servers {
		keys[strings.ToLower(server.Name)] = true
		if server.URL != "" {
			keys[serverURLKey(server.URL)] = true
		}
	}
	return keys
}

func (k ConfiguredKeys) Has(entry catalog.Entry) bool {
	return k[strings.ToLower(entry.Name)] || k[serverURLKey(entry.URL)]
}

// SameServerURL reports whether two URLs name one server, ignoring how the scheme and host are spelled
// and a trailing slash.
func SameServerURL(a, b string) bool {
	return serverURLKey(a) == serverURLKey(b)
}

func serverURLKey(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	host := transport.DialedHost(u)
	if host == "" {
		return rawURL
	}
	u.Host = strings.Replace(u.Host, u.Hostname(), host, 1)
	u.Path = strings.TrimSuffix(u.Path, "/")
	return u.String()
}
