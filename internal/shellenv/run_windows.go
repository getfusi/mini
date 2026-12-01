package shellenv

import (
	"context"
	"errors"
)

// LoginShell is empty on Windows, where apps inherit the user's environment and there's no
// profile to read.
func LoginShell(context.Context) string { return "" }

func runShell(context.Context, string, string) ([]byte, error) {
	return nil, errors.New("shell profiles aren't read on Windows")
}
