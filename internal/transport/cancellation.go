package transport

import "time"

// A best-effort notice for a caller that has already given up, so it gets only a short bound.
const upstreamCancelTimeout = 250 * time.Millisecond

// The spec forbids cancelling initialize; server/discover belongs to the same handshake.
func cancellable(method string) bool {
	return method != "initialize" && method != "server/discover"
}
