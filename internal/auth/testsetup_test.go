//go:build test

package auth_test

import "github.com/getfusi/mini/internal/auth"

func init() {
	auth.UseLoopbackHTTPClient()
}
