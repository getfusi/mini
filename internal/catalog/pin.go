package catalog

import (
	"net/url"
	"strings"

	"github.com/getfusi/mini/internal/transport"
)

// PinHosts keeps each name this build ships at the host it ships it with. The published catalog
// is unsigned, so a bad push could otherwise send `mini init --add github` to another host, next
// to a setup comment asking for a GitHub token.
func PinHosts(published, builtIn Catalog) Catalog {
	known := make(map[string]Entry, len(builtIn.Entries))
	for _, entry := range builtIn.Entries {
		known[strings.ToLower(entry.Name)] = entry
	}
	pinned := published
	pinned.Entries = make([]Entry, len(published.Entries))
	for i, entry := range published.Entries {
		if shipped, ok := known[strings.ToLower(entry.Name)]; ok && Host(shipped.URL) != Host(entry.URL) {
			entry = shipped
		}
		pinned.Entries[i] = entry
	}
	return pinned
}

// Host is the host mini connects to for the URL, or "" when it has none.
func Host(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	return transport.DialedHost(u)
}
