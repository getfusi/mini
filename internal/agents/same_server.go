package agents

import (
	"maps"
	"os/exec"
	"path/filepath"
	"slices"

	"github.com/getfusi/mini/internal/config"
)

func SameServer(a, b config.ServerConfig) bool {
	sameLaunch := transportOrStdio(a.Transport) == transportOrStdio(b.Transport) &&
		a.URL == b.URL && a.Command == b.Command && slices.Equal(a.Args, b.Args)
	// Agents keep tokens in env and headers, so the same URL with another token is another server.
	return sameLaunch && slices.Equal(slices.Sorted(slices.Values(a.Env)), slices.Sorted(slices.Values(b.Env))) &&
		maps.Equal(a.Headers, b.Headers)
}

func transportOrStdio(transport config.TransportKind) config.TransportKind {
	if transport == "" {
		return config.TransportStdio
	}
	return transport
}

// IsMiniEntry reports whether an agent entry runs mini itself, so mini is never imported into
// mini. A command named mini with connect or serve counts even when it isn't this binary.
func IsMiniEntry(sc config.ServerConfig, selfPath string) bool {
	if isSelfCommand(sc.Command, selfPath) {
		return true
	}
	base := filepath.Base(sc.Command)
	return (base == "mini" || base == "mini.exe") &&
		(slices.Contains(sc.Args, "connect") || slices.Contains(sc.Args, "serve"))
}

// isSelfCommand handles bare names, symlinks, and alternate build paths of the running binary.
func isSelfCommand(cmd, selfPath string) bool {
	if cmd == "" || selfPath == "" {
		return false
	}
	resolved := resolveExe(cmd)
	return resolved == resolveExe(selfPath) || resolved == resolveExe(filepath.Base(selfPath))
}

// resolveExe returns p unchanged when it can't be resolved.
func resolveExe(p string) string {
	if !filepath.IsAbs(p) {
		if found, err := exec.LookPath(p); err == nil {
			p = found
		}
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}
