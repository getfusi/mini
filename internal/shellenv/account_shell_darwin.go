package shellenv

import (
	"context"
	"os/exec"
	"os/user"
	"strings"
)

// macOS keeps accounts in Directory Services; /etc/passwd lists only system accounts.
func accountShell(ctx context.Context) string {
	u, err := user.Current()
	if err != nil {
		return ""
	}
	out, err := exec.CommandContext(ctx, "dscl", ".", "-read", "/Users/"+u.Username, "UserShell").Output()
	if err != nil {
		return ""
	}
	_, shell, _ := strings.Cut(strings.TrimSpace(string(out)), "UserShell: ")
	return shell
}
