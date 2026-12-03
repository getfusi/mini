//go:build test

package auth

import (
	"html"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const secretURL = "https://auth.example/authorize?client_id=c&state=SECRET-STATE&code_challenge=SECRET-CHALLENGE"

func TestBrowserLaunchCommand_EveryOpener_ArgvHoldsNoSecret(t *testing.T) {
	for _, tc := range []struct{ name, goos, command string }{
		{"darwin", "darwin", ""},
		{"linux", "linux", ""},
		{"windows", "windows", ""},
		{"browser_command", "linux", `firefox --profile "work"`},
		{"browser_command on windows", "windows", "firefox.exe -new-tab"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := Browser{Command: tc.command, LaunchDir: t.TempDir()}

			cmd, err := b.launchCommand(tc.goos, secretURL)
			if err != nil {
				t.Fatalf("launchCommand: %v", err)
			}

			if argv := strings.Join(cmd.Args, " "); strings.Contains(argv, "SECRET") {
				t.Fatalf("argv %q carries the URL's secrets; other local users can read it", cmd.Args)
			}
		})
	}
}

func TestBrowserLaunchCommand_Launcher_IsPrivatePageRedirectingToURL(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "launch")
	cmd, err := Browser{LaunchDir: dir}.launchCommand("linux", secretURL)
	if err != nil {
		t.Fatalf("launchCommand: %v", err)
	}
	path := launcherPath(t, cmd.Args[len(cmd.Args)-1])

	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 || filepath.Dir(path) != dir {
		t.Fatalf("launcher %s: mode %v, err %v; want a 0600 file in %s", path, info.Mode(), err, dir)
	}
	page, err := os.ReadFile(path) //fileiolint:allow reading the launcher under test
	if err != nil {
		t.Fatal(err)
	}
	wantRefresh := `content="0;url=https://auth.example/authorize?client_id=c&amp;state=SECRET-STATE&amp;`
	if !strings.Contains(string(page), wantRefresh) || !strings.Contains(string(page), `content="no-referrer"`) {
		t.Fatalf("launcher page = %s, want a no-referrer refresh to the escaped URL", page)
	}
}

func TestWriteLauncher_StaleLauncher_IsRemovedOnNextLaunch(t *testing.T) {
	dir := t.TempDir()
	stale := filepath.Join(dir, "open-old.html")
	unrelated := filepath.Join(dir, "notes.txt")
	for _, path := range []string{stale, unrelated} {
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil { //fileiolint:allow test setup
			t.Fatal(err)
		}
		old := time.Now().Add(-2 * launcherLifetime) //nolint:clocklint // file mtimes are wall time
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := writeLauncher(dir, secretURL); err != nil {
		t.Fatalf("writeLauncher: %v", err)
	}

	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Errorf("stale launcher still present (err %v)", err)
	}
	if _, err := os.Stat(unrelated); err != nil {
		t.Errorf("unrelated file was removed: %v", err)
	}
}

func launcherPath(t *testing.T, target string) string {
	t.Helper()
	u, err := url.Parse(target)
	if err != nil || u.Scheme != "file" {
		t.Fatalf("browser target = %q, want a file:// launcher", target)
	}
	return filepath.FromSlash(u.Path)
}

func TestLauncherPage_saysWhatOpensAndLoadsNothingButTheTarget(t *testing.T) {
	for _, tc := range []struct{ target, want string }{
		{secretURL, "Opening sign-in…"},
		{"http://127.0.0.1:51234/#t=SECRET-ENTRY", "Opening mini…"},
	} {
		page := string(launcherPage(tc.target))

		if !strings.Contains(page, "<p>"+tc.want+"</p>") || !strings.Contains(page, `class="spinner"`) {
			t.Errorf("launcher for %s = %q, want a spinner saying %q", tc.target, page, tc.want)
		}
		escaped := html.EscapeString(tc.target)
		rest := strings.ReplaceAll(page, escaped, "")
		if strings.Contains(rest, "://") || strings.Contains(rest, "src=") || strings.Contains(rest, "url(") ||
			strings.Contains(rest, "<link") || strings.Contains(rest, "@import") {
			t.Errorf("launcher for %s refers to something besides its target: %q", tc.target, rest)
		}
		if !strings.Contains(page, `http-equiv="refresh" content="0;url=`+escaped+`"`) {
			t.Errorf("launcher for %s doesn't redirect at once: %q", tc.target, page)
		}
	}
}
