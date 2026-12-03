//go:build !windows

package shellenv

import (
	"context"
	"os"
)

// LoginShell is $SHELL, else the user's shell from the account database, else /bin/sh.
func LoginShell(ctx context.Context) string {
	if shell := os.Getenv("SHELL"); shell != "" {
		return shell
	}
	if shell := accountShell(ctx); shell != "" {
		return shell
	}
	return "/bin/sh"
}
