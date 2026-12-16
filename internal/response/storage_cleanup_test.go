//go:build test

package response

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/getfusi/mini/internal/testutil"
)

func TestRemoveExpired_removesOnlyExpiredResponsesByTheirName(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	expired := filepath.Join(dir, epochBase(now.Add(-2*time.Hour))+"_a1b2.json")
	testutil.WriteFile(t, expired, `{"ok":true}`)
	fresh := filepath.Join(dir, epochBase(now)+".json")
	testutil.WriteFile(t, fresh, `{}`)
	unnamed := []string{
		"notes.json", "old.txt", epochBase(now.Add(-2*time.Hour)) + ".raw.json",
		"1700000000.json", "20240101_backup.json", "+42.json",
		"0001700000000.json", epochBase(now.Add(-2*time.Hour)) + ".txt",
	}
	for _, name := range unnamed {
		testutil.WriteFile(t, filepath.Join(dir, name), "not a response")
	}
	emptyDir := epochBase(now.Add(-2*time.Hour)) + ".json"
	if err := os.Mkdir(filepath.Join(dir, emptyDir), 0o700); err != nil {
		t.Fatal(err)
	}

	removed, freed, err := RemoveExpired(StoreConfig{Dir: dir, TTL: time.Hour}, now)
	if err != nil || removed != 1 || freed != int64(len(`{"ok":true}`)) {
		t.Fatalf("RemoveExpired = (%d, %d, %v), want (1, %d, nil)", removed, freed, err, len(`{"ok":true}`))
	}
	if _, err := os.Stat(expired); !os.IsNotExist(err) {
		t.Errorf("expired response stat error = %v, want not-exist", err)
	}
	for _, name := range append(unnamed, filepath.Base(fresh), emptyDir) {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("%s was removed: %v", name, err)
		}
	}
}

func TestRemoveExpired_aMissingDirectoryHasNothingToRemove(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "never-created")
	removed, freed, err := RemoveExpired(StoreConfig{Dir: dir, TTL: time.Hour}, time.Now())
	if err != nil || removed != 0 || freed != 0 {
		t.Fatalf("RemoveExpired = (%d, %d, %v), want (0, 0, nil)", removed, freed, err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("response directory stat error = %v, want it left uncreated", err)
	}
}

func TestRemoveExpired_keepsGoingPastAResponseItCannotRemove(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	blocked := filepath.Join(dir, epochBase(now.Add(-3*time.Hour))+".json")
	removable := filepath.Join(dir, epochBase(now.Add(-2*time.Hour))+".json")
	testutil.WriteFile(t, blocked, "{}")
	testutil.WriteFile(t, removable, `{"ok":true}`)
	entries := readDir(t, dir)
	replaceWithNonEmptyDir(t, blocked)

	removed, freed, err := removeExpiredEntries(StoreConfig{Dir: dir, TTL: time.Hour}, entries, now)
	if err == nil || removed != 1 || freed != int64(len(`{"ok":true}`)) {
		t.Fatalf("removeExpiredEntries = (%d, %d, %v), want (1, %d, the blocked file's error)",
			removed, freed, err, len(`{"ok":true}`))
	}
	if _, err := os.Stat(removable); !os.IsNotExist(err) {
		t.Errorf("response after the blocked one stat error = %v, want not-exist", err)
	}
}

func TestRemoveResponseFile_reportsTheCauseAndNameOnceButNotThePathOrContents(t *testing.T) {
	cases := map[string]func(t *testing.T, dir, path string){
		"remove fails": func(t *testing.T, _, path string) { replaceWithNonEmptyDir(t, path) },
		"read fails": func(t *testing.T, dir, _ string) {
			if err := os.RemoveAll(dir); err != nil {
				t.Fatal(err)
			}
			testutil.WriteFile(t, dir, "private contents")
		},
	}
	for name, breakIt := range cases {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "responses")
			file := epochBase(time.Now()) + ".json"
			testutil.WriteFile(t, filepath.Join(dir, file), "{}")
			entries := readDir(t, dir)
			breakIt(t, dir, filepath.Join(dir, file))

			_, removed, err := removeResponseFile(dir, entries[0])
			var cause syscall.Errno
			if removed || !errors.As(err, &cause) {
				t.Fatalf("removeResponseFile = (removed %t, %v), want an error that keeps its cause", removed, err)
			}
			msg := err.Error()
			if strings.Count(msg, file) != 1 || strings.Contains(msg, dir) ||
				strings.Contains(msg, "private contents") {
				t.Errorf("error %q should name %s once and show neither its directory nor any contents", msg, file)
			}
		})
	}
}

func TestRemoveResponseFile_aVanishedFileIsNotAnError(t *testing.T) {
	dir := t.TempDir()
	name := epochBase(time.Now()) + ".json"
	testutil.WriteFile(t, filepath.Join(dir, name), "{}")
	entries := readDir(t, dir)
	if removeErr := os.Remove(filepath.Join(dir, name)); removeErr != nil {
		t.Fatal(removeErr)
	}

	if _, removed, err := removeResponseFile(dir, entries[0]); removed || err != nil {
		t.Fatalf("removeResponseFile = (removed %t, %v), want (false, nil)", removed, err)
	}
}

func readDir(t *testing.T, dir string) []os.DirEntry {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	return entries
}

// replaceWithNonEmptyDir makes removing path fail portably, even as root, while an entry read before still
// describes it as a file.
func replaceWithNonEmptyDir(t *testing.T, path string) {
	t.Helper()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	testutil.WriteFile(t, filepath.Join(path, "child"), "private contents")
}
