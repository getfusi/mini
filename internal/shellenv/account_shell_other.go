//go:build !windows && !darwin

package shellenv

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

func accountShell(ctx context.Context) string {
	out, err := exec.CommandContext(ctx, "getent", "passwd", strconv.Itoa(os.Getuid())).Output()
	if err != nil {
		return ""
	}
	return passwdShell(string(out))
}

func passwdShell(line string) string {
	fields := strings.Split(strings.TrimSpace(line), ":")
	if len(fields) != 7 {
		return ""
	}
	return fields[6]
}
