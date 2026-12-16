//go:build test

package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/testutil"
)

func TestRunCleanup(t *testing.T) {
	t.Run("no responses directory prints nothing to clean up", func(t *testing.T) {
		dir := t.TempDir()
		var out bytes.Buffer
		if err := runCleanup(dir, &out, clock.NewFake()); err != nil {
			t.Fatalf("runCleanup: %v", err)
		}
		if !strings.Contains(out.String(), "nothing to clean up") {
			t.Errorf("output = %q, want 'nothing to clean up'", out.String())
		}
	})

	t.Run("reports removed count and freed bytes for expired files", func(t *testing.T) {
		dir := t.TempDir()
		fakeClock := clock.NewFake()
		writeResponseFile(t, filepath.Join(dir, "internal", "responses"), fakeClock.Now().Add(-30*24*time.Hour))

		var out bytes.Buffer
		if err := runCleanup(dir, &out, fakeClock); err != nil {
			t.Fatalf("runCleanup: %v", err)
		}
		got := out.String()
		if !strings.Contains(got, "removed 1 file(s)") {
			t.Errorf("output = %q, want 'removed 1 file(s)'", got)
		}
		if !strings.Contains(got, "freed") {
			t.Errorf("output = %q, want 'freed' bytes info", got)
		}
	})

	t.Run("removes only expired response files from a shared directory", func(t *testing.T) {
		dir := t.TempDir()
		respDir := filepath.Join(dir, "shared")
		testutil.WriteFile(t, filepath.Join(dir, "config.yaml"), "response_dir: "+respDir+"\nresponse_ttl: 1h\n")
		fakeClock := clock.NewFake()
		past := fakeClock.Now().Add(-2 * time.Hour) // past response_ttl but within the 24h default
		expired := writeResponseFile(t, respDir, past)
		fresh := writeResponseFile(t, respDir, fakeClock.Now())
		unrelated := filepath.Join(respDir, "notes.txt")
		testutil.WriteFile(t, unrelated, "not mini's")
		if err := os.Chtimes(unrelated, past, past); err != nil {
			t.Fatal(err)
		}

		var out bytes.Buffer
		if err := runCleanup(dir, &out, fakeClock); err != nil {
			t.Fatalf("runCleanup: %v", err)
		}
		if _, err := os.Stat(expired); !os.IsNotExist(err) {
			t.Errorf("expired response stat error = %v, want not-exist", err)
		}
		if _, err := os.Stat(fresh); err != nil {
			t.Errorf("fresh response was removed: %v", err)
		}
		if _, err := os.Stat(unrelated); err != nil {
			t.Errorf("unrelated file was removed: %v", err)
		}
		if !strings.Contains(out.String(), "removed 1 file(s)") {
			t.Errorf("output = %q, want 'removed 1 file(s)'", out.String())
		}
	})

	t.Run("does not remove fresh files", func(t *testing.T) {
		dir := t.TempDir()
		fakeClock := clock.NewFake()
		freshJSON := writeResponseFile(t, filepath.Join(dir, "internal", "responses"), fakeClock.Now())
		var out bytes.Buffer
		runCleanup(dir, &out, fakeClock) //nolint:errcheck

		if _, err := os.Stat(freshJSON); err != nil {
			t.Errorf("fresh response was removed: %v", err)
		}
		if !strings.Contains(out.String(), "nothing to clean up") {
			t.Errorf("output = %q, want 'nothing to clean up'", out.String())
		}
	})
}

func writeResponseFile(t *testing.T, dir string, written time.Time) string {
	t.Helper()
	path := filepath.Join(dir, fmt.Sprintf("%d.json", written.UnixMilli()))
	testutil.WriteFile(t, path, `{"ok":true}`)
	if err := os.Chtimes(path, written, written); err != nil {
		t.Fatal(err)
	}
	return path
}
