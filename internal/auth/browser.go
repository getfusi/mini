package auth

import (
	"os/exec"
	"runtime"
	"strings"
)

// Browser opens URLs that carry secrets, such as a login's state or a config page's one-time
// link. Other local users can read every process's argv (ps on macOS, /proc on Linux), so the
// browser is handed a private launcher file that redirects to the URL, never the URL itself.
type Browser struct {
	// Command overrides the platform's opener; on non-Windows it runs through sh so quoted
	// arguments (e.g. "Google Chrome") work.
	Command string
	// LaunchDir is required; LaunchDir(configDir) is the private directory to pass.
	LaunchDir string
}

func (b Browser) Open(url string) error {
	cmd, err := b.launchCommand(runtime.GOOS, url)
	if err != nil {
		return err
	}
	return startAndReap(cmd)
}

func (b Browser) launchCommand(goos, url string) (*exec.Cmd, error) {
	target, err := writeLauncher(b.LaunchDir, url)
	if err != nil {
		return nil, err
	}
	return b.command(goos, target), nil
}

func (b Browser) command(goos, target string) *exec.Cmd {
	if b.Command == "" {
		return platformBrowserCommand(goos, target)
	}
	if goos == "windows" {
		parts := strings.Fields(b.Command)
		if len(parts) == 0 {
			return nil
		}
		return exec.Command(parts[0], append(parts[1:], target)...)
	}
	return unixBrowserCommand(b.Command, target)
}

func unixBrowserCommand(browserCmd, url string) *exec.Cmd {
	return exec.Command("sh", "-c", browserCmd+` "$1"`, "--", url)
}

func platformBrowserCommand(goos, url string) *exec.Cmd {
	switch goos {
	case "darwin":
		return exec.Command("open", url)
	case "linux":
		return exec.Command("xdg-open", url)
	case "windows":
		// Not cmd /c start: cmd.exe treats the URL's & as a command separator, so it cut every
		// login URL short and let an authorization endpoint run commands.
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		return nil
	}
}

func startAndReap(cmd *exec.Cmd) error {
	if cmd == nil {
		return nil
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	//nolint:errcheck // Browser launch is best-effort; the displayed login URL remains available if it fails.
	go func() { _ = cmd.Wait() }()
	return nil
}
