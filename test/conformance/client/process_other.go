//go:build !unix

package main

import (
	"context"
	"os/exec"
)

func miniCommand(ctx context.Context, bin string, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, bin, args...)
}
