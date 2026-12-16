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
	unnamed := []string{"notes.json", "old.txt", epochBase(now.Add(-2*time.Hour)) + ".raw.json"}
	for _, name := range unnamed {
		testutil.WriteFile(t, filepath.Join(dir, name), "not a response")
	}

	removed, freed, err := RemoveExpired(StoreConfig{Dir: dir, TTL: time.Hour}, now)
	if err != nil || removed != 1 || freed != int64(len(`{"ok":true}`)) {
		t.Fatalf("RemoveExpired = (%d, %d, %v), want (1, %d, nil)", removed, freed, err, len(`{"ok":true}`))
	}
	if _, err := os.Stat(expired); !os.IsNotExist(err) {
		t.Errorf("expired response stat error = %v, want not-exist", err)
	}
	for _, name := range append(unnamed, filepath.Base(fresh)) {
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

func TestRemoveResponseFile_reportsTheCauseAndNameButNotTheContents(t *testing.T) {
	dir := t.TempDir()
	name := epochBase(time.Now()) + ".json"
	testutil.WriteFile(t, filepath.Join(dir, name), "{}")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	blocked := filepath.Join(dir, name)
	if removeErr := os.Remove(blocked); removeErr != nil {
		t.Fatal(removeErr)
	}
	testutil.WriteFile(t, filepath.Join(blocked, "child"), "private contents")

	_, removed, err := removeResponseFile(dir, entries[0])
	var cause syscall.Errno
	if removed || !errors.As(err, &cause) {
		t.Fatalf("removeResponseFile = (removed %t, %v), want a removal error that keeps its cause", removed, err)
	}
	if !strings.Contains(err.Error(), name) || strings.Contains(err.Error(), "private contents") {
		t.Errorf("error %q lacks the file name or shows its contents", err)
	}
}

func TestRemoveResponseFile_aVanishedFileIsNotAnError(t *testing.T) {
	dir := t.TempDir()
	name := epochBase(time.Now()) + ".json"
	testutil.WriteFile(t, filepath.Join(dir, name), "{}")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if removeErr := os.Remove(filepath.Join(dir, name)); removeErr != nil {
		t.Fatal(removeErr)
	}

	if _, removed, err := removeResponseFile(dir, entries[0]); removed || err != nil {
		t.Fatalf("removeResponseFile = (removed %t, %v), want (false, nil)", removed, err)
	}
}
