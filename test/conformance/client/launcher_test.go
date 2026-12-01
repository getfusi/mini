//go:build test

package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/getfusi/mini/internal/auth"
)

// The launcher is mini's own, so a change to its page that the stand-in browser can't follow fails here.
func TestReadLauncherTarget_minisLauncherPage_yieldsTheURLWithItsQueryIntact(t *testing.T) {
	dir := t.TempDir()
	captured := filepath.Join(dir, "launcher-url")
	browser := auth.Browser{
		Command:   `printf %s "$1" >` + shellQuote(captured) + `; :`,
		LaunchDir: filepath.Join(dir, "launch"),
	}
	want := "http://127.0.0.1:1/authorize?client_id=a&state=b'c&redirect_uri=http%3A%2F%2F127.0.0.1%3A6464%2Fcallback"
	if err := browser.Open(want); err != nil {
		t.Fatal(err)
	}
	launcher := waitForFile(t, captured)
	got, err := readLauncherTarget(launcher)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("launcher target = %q, want %q", got, want)
	}
}

func TestLauncherTarget_pageWithoutARefresh_isAnError(t *testing.T) {
	if got, err := launcherTarget([]byte(`<!doctype html><p>nothing to follow</p>`)); err == nil {
		t.Fatalf("launcherTarget() = %q, want an error", got)
	}
}

func TestFollowLauncher_redirectingTarget_reachesTheFinalPage(t *testing.T) {
	reached := make(chan struct{}, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/authorize", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/callback?code=x&state="+r.URL.Query().Get("state"), http.StatusFound)
	})
	mux.HandleFunc("/callback", func(_ http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("state") == "s1" {
			reached <- struct{}{}
		}
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	page := `<meta http-equiv="refresh" content="0;url=` + server.URL + `/authorize?client_id=c&amp;state=s1">`
	launcher := filepath.Join(t.TempDir(), "open.html")
	if err := os.WriteFile(launcher, []byte(page), 0o600); err != nil { //fileiolint:allow test setup
		t.Fatal(err)
	}
	if err := followLauncher("file://" + launcher); err != nil {
		t.Fatal(err)
	}
	select {
	case <-reached:
	default:
		t.Fatal("the callback wasn't reached with the unescaped state")
	}
}

func waitForFile(t *testing.T, path string) string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second) //nolint:clocklint // polls for a file another process writes
	for time.Now().Before(deadline) {           //nolint:clocklint // polls for a file another process writes
		if data, err := os.ReadFile(path); err == nil && len(data) > 0 { //fileiolint:allow reading the captured URL
			return string(data)
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("%s was never written", path)
	return ""
}
