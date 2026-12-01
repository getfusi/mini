//go:build test

package provider_test

import "github.com/getfusi/mini/internal/auth"

func init() {
	auth.UseLoopbackHTTPClient()
}
