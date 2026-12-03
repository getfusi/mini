//go:build test

package main

import "github.com/getfusi/mini/internal/auth"

func init() {
	auth.UseLoopbackHTTPClient()
	auth.UseEphemeralCallbackPort()
	// Starting mini runs os.Executable, which here is the test binary, not mini.
	daemonLocatorFor = func(string) daemonLocator { return unreachableDaemon }
}
