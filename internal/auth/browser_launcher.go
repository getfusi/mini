package auth

import (
	"errors"
	"fmt"
	"html"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/getfusi/mini/internal/fileio"
	"github.com/getfusi/mini/internal/randutil"
)

// launcherLifetime outlasts a browser's cold start; the secrets a launcher holds expire sooner
// (a config link after a minute) or are useless once the login they belong to ends.
const launcherLifetime = 10 * time.Minute

func LaunchDir(configDir string) string { return filepath.Join(configDir, "internal", "launch") }

func writeLauncher(dir, target string) (string, error) {
	if dir == "" {
		return "", errors.New("browser launcher: no launch directory")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("browser launcher: %w", err)
	}
	removeStaleLaunchers(dir)
	path := filepath.Join(dir, "open-"+randutil.HexString(16)+".html")
	// Created exclusively, so a file planted in the directory is never reused.
	if err := fileio.CreateFile(path, launcherPage(target), 0o600); err != nil {
		return "", fmt.Errorf("browser launcher: %w", err)
	}
	// A short-lived CLI exits before this fires; the next launch's sweep removes its file instead.
	time.AfterFunc(launcherLifetime, func() { _ = os.Remove(path) }) //nolint:errcheck // best-effort cleanup
	return fileURL(path), nil
}

// The page shows only for the moment before the redirect, so it is styled inline: a file:// page can't load
// mini's theme, and anything fetched would flash the unstyled page first.
const launcherStyle = `<style>
:root { --bg: #F7F7F9; --ink: #16141D; --muted: #55525E; --track: #E2E1E7; --primary: #5B2BD9; color-scheme: light dark; }
@media (prefers-color-scheme: dark) { :root { --bg: #1D1E24; --ink: #EEEEF2; --muted: #AAAAB4; --track: #35363F; --primary: #A88BFF; } }
html, body { height: 100%; margin: 0; }
body { display: grid; place-content: center; justify-items: center; gap: 14px; background: var(--bg); color: var(--ink);
  font: 15px/1.4 system-ui, -apple-system, "Segoe UI", sans-serif; }
.spinner { width: 28px; height: 28px; border: 3px solid var(--track); border-top-color: var(--primary); border-radius: 50%; }
@media (prefers-reduced-motion: no-preference) { .spinner { animation: spin .8s linear infinite; } }
@keyframes spin { to { transform: rotate(360deg); } }
p { margin: 0; }
a { color: var(--muted); font-size: 13px; }
</style>`

func launcherPage(target string) []byte {
	escaped := html.EscapeString(target)
	label := launcherLabel(target)
	return []byte(`<!doctype html><html lang="en"><meta charset="utf-8"><meta name="referrer" content="no-referrer">` +
		`<meta name="viewport" content="width=device-width, initial-scale=1">` +
		`<meta http-equiv="refresh" content="0;url=` + escaped + `"><title>` + label + `</title>` + launcherStyle +
		`<div class="spinner" role="presentation"></div><p>` + label + `</p>` +
		`<a href="` + escaped + `">Continue</a></html>`)
}

// mini opens only its own pages on loopback; every other URL it opens is a provider's sign-in.
func launcherLabel(target string) string {
	u, err := url.Parse(target)
	if err == nil && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost") {
		return "Opening mini…"
	}
	return "Opening sign-in…"
}

func fileURL(path string) string {
	slashed := filepath.ToSlash(path)
	if !strings.HasPrefix(slashed, "/") {
		slashed = "/" + slashed // a Windows drive path, C:/…
	}
	return (&url.URL{Scheme: "file", Path: slashed}).String()
}

func removeStaleLaunchers(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-launcherLifetime) //nolint:clocklint // compared with file mtimes, which are wall time
	for _, entry := range entries {
		if launcherExpired(entry, cutoff) {
			_ = os.Remove(filepath.Join(dir, entry.Name())) //nolint:errcheck // best-effort cleanup
		}
	}
}

func launcherExpired(entry fs.DirEntry, cutoff time.Time) bool {
	if !strings.HasPrefix(entry.Name(), "open-") || !strings.HasSuffix(entry.Name(), ".html") {
		return false
	}
	info, err := entry.Info()
	return err == nil && info.ModTime().Before(cutoff)
}
