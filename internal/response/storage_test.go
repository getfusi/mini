//go:build test

package response

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/testutil"
)

func newTestStore(t *testing.T, cfg StoreConfig) *Store {
	t.Helper()
	if cfg.Dir == "" {
		cfg.Dir = t.TempDir()
	}
	if cfg.Clock == nil {
		cfg.Clock = clock.NewFake()
	}
	s, err := NewStore(cfg)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(s.Close)
	return s
}

func newStore(t *testing.T) *Store {
	t.Helper()
	return newTestStore(t, StoreConfig{TTL: time.Hour, BudgetMB: 100, CleanupInterval: time.Hour})
}

func assertStoreEmpty(t *testing.T, s *Store, key string) {
	t.Helper()
	count, used := s.Stats()
	if count != 0 {
		t.Errorf("expected 0 files after eviction, got %d", count)
	}
	if used != 0 {
		t.Errorf("expected 0 bytes after eviction, got %d", used)
	}
	if _, err := os.Stat(filepath.Join(s.dir, key+".json")); !os.IsNotExist(err) {
		t.Errorf("expected file to be deleted after TTL expiry")
	}
}

func concurrentWriteRaw(s *Store, n int) []error {
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, errs[idx] = s.WriteRaw([]byte(fmt.Sprintf(`{"i":%d}`, idx)))
		}(i)
	}
	wg.Wait()
	return errs
}

func epochBase(at time.Time) string {
	return fmt.Sprintf("%d", at.UnixMilli())
}

func TestNewStore_invalidDir(t *testing.T) {
	f, _ := os.CreateTemp(t.TempDir(), "file")
	f.Close()
	_, err := NewStore(
		StoreConfig{Dir: f.Name() + "/subdir", TTL: time.Hour, BudgetMB: 100, CleanupInterval: time.Hour},
	)
	if err == nil {
		t.Error("expected error when creating store in invalid path")
	}
}

func TestEvictExpired_keepsNonExpired(t *testing.T) {
	s := newStore(t)
	s.WriteRaw([]byte(`{"a":1}`)) //nolint:errcheck
	s.WriteRaw([]byte(`{"b":2}`)) //nolint:errcheck

	s.evictExpired()

	count, _ := s.Stats()
	if count != 2 {
		t.Errorf("expected 2 files after non-expiring eviction, got %d", count)
	}
}

func TestEvictExpired_removesExpiredFiles(t *testing.T) {
	fakeClock := clock.NewFake()
	dir := t.TempDir()
	s := newTestStore(
		t,
		StoreConfig{Dir: dir, TTL: time.Minute, BudgetMB: 100, CleanupInterval: time.Hour, Clock: fakeClock},
	)

	key, err := s.WriteRaw([]byte(`{"ok":true}`))
	if err != nil {
		t.Fatalf("WriteRaw: %v", err)
	}
	fakeClock.Advance(2 * time.Minute)
	s.evictExpired()
	assertStoreEmpty(t, s, key)
}

func TestEvictExpired_removesRawFile(t *testing.T) {
	fakeClock := clock.NewFake()
	dir := t.TempDir()
	s := newTestStore(
		t,
		StoreConfig{Dir: dir, TTL: time.Minute, BudgetMB: 100, CleanupInterval: time.Hour, Clock: fakeClock},
	)

	key, err := s.WriteRaw([]byte(`{"full":"data"}`))
	if err != nil {
		t.Fatalf("WriteRaw: %v", err)
	}

	fakeClock.Advance(2 * time.Minute)
	s.evictExpired()

	if _, err := os.Stat(filepath.Join(s.dir, key+".json")); !os.IsNotExist(err) {
		t.Error("raw file should be deleted after TTL")
	}
}

func TestCleanupLoop_evictsExpiredFilesAutomatically(t *testing.T) {
	fakeClock := clock.NewFake()
	dir := t.TempDir()
	evicted := make(chan struct{}, 1)
	s := newTestStore(
		t,
		StoreConfig{
			Dir:             dir,
			TTL:             time.Minute,
			BudgetMB:        100,
			CleanupInterval: 5 * time.Minute,
			Clock:           fakeClock,
			AfterEvict:      func() { evicted <- struct{}{} },
		},
	)

	key, _ := s.WriteRaw([]byte(`{"test":true}`))

	if err := fakeClock.BlockUntilContext(t.Context(), 1); err != nil {
		t.Fatalf("waiting for cleanup timer: %v", err)
	}
	fakeClock.Advance(time.Minute + 5*time.Minute)

	select {
	case <-evicted:
	case <-t.Context().Done():
		t.Fatal("cleanup loop did not run")
	}
	if _, err := os.Stat(filepath.Join(s.dir, key+".json")); !os.IsNotExist(err) {
		t.Error("cleanup loop did not evict expired file")
	}
}

func TestLoadExisting_picksUpFilesFromPreviousSession(t *testing.T) {
	dir := t.TempDir()
	s1, _ := NewStore(StoreConfig{Dir: dir, TTL: time.Hour, BudgetMB: 100, CleanupInterval: time.Hour})
	s1.WriteRaw([]byte(`{"session":1}`)) //nolint:errcheck
	s1.WriteRaw([]byte(`{"session":2}`)) //nolint:errcheck
	s1.Close()
	testutil.WriteFile(t, filepath.Join(dir, epochBase(time.Now().Add(-time.Minute))+"_beef.json"), `{"collided":true}`)

	s2, _ := NewStore(StoreConfig{Dir: dir, TTL: time.Hour, BudgetMB: 100, CleanupInterval: time.Hour})
	defer s2.Close()

	count, _ := s2.Stats()
	if count != 3 {
		t.Errorf("expected 3 files loaded from previous session, got %d", count)
	}
}

func TestLoadExisting_evictsExpiredFromPreviousSession(t *testing.T) {
	fc := clock.NewFake()
	dir := t.TempDir()

	s1 := newTestStore(t, StoreConfig{Dir: dir, TTL: time.Minute, BudgetMB: 100, CleanupInterval: time.Hour, Clock: fc})
	s1.WriteRaw([]byte(`{"old":true}`)) //nolint:errcheck
	s1.Close()

	fc.Advance(2 * time.Minute)
	s2 := newTestStore(t, StoreConfig{Dir: dir, TTL: time.Minute, BudgetMB: 100, CleanupInterval: time.Hour, Clock: fc})
	defer s2.Close()

	count, _ := s2.Stats()
	if count != 0 {
		t.Errorf("expected 0 files (expired on load), got %d", count)
	}
}

func TestLoadExisting_ignoresFilesTheStoreDidNotName(t *testing.T) {
	dir := t.TempDir()
	names := []string{
		"not-a-timestamp.json",
		"1700000000.json",
		"20240101_backup.json",
		"+42.json",
		"0001700000000.json",
	}
	for _, name := range names {
		testutil.WriteFile(t, filepath.Join(dir, name), `{}`)
	}
	s, _ := NewStore(StoreConfig{Dir: dir, TTL: time.Hour, BudgetMB: 100, CleanupInterval: time.Hour})
	defer s.Close()

	if count, _ := s.Stats(); count != 0 {
		t.Errorf("loaded %d files, want files the store did not name ignored", count)
	}
	for _, name := range names {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("%s was removed: %v", name, err)
		}
	}
}

func TestLoadEntry_recordsSize(t *testing.T) {
	dir := t.TempDir()
	slimPath := filepath.Join(dir, epochBase(time.Now())+".json")
	data := []byte(`{"ok":true}`)
	testutil.WriteFileBytes(t, slimPath, data)
	s := &Store{dir: dir, ttl: time.Hour}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if e.Name() == filepath.Base(slimPath) {
			s.loadEntry(e, time.Now())
		}
	}
	if len(s.files) != 1 {
		t.Fatalf("expected 1 loaded file, got %d", len(s.files))
	}
	if s.usedBytes != int64(len(data)) {
		t.Fatalf("usedBytes = %d, want %d", s.usedBytes, len(data))
	}
}

func TestLoadEntry_skipsRawCompanionFiles(t *testing.T) {
	dir := t.TempDir()
	rawPath := filepath.Join(dir, epochBase(time.Now())+".raw.json")
	testutil.WriteFile(t, rawPath, `{"full":"data"}`)
	s := &Store{dir: dir, ttl: time.Hour}
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		s.loadEntry(entry, time.Now())
	}
	if len(s.files) != 0 {
		t.Fatalf("expected raw companion file to be skipped, got %d entries", len(s.files))
	}
}

func TestEvictOvershoot_concurrentWritesBudgetEnforced(t *testing.T) {
	dir := t.TempDir()
	s, _ := NewStore(StoreConfig{Dir: dir, TTL: time.Hour, BudgetMB: 1, CleanupInterval: time.Hour})
	defer s.Close()

	chunk := []byte(`{"data":"` + strings.Repeat("x", 600*1024) + `"}`)
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.WriteRaw(chunk) //nolint:errcheck
		}()
	}
	wg.Wait()

	_, usedBytes := s.Stats()
	if usedBytes > int64(1*1024*1024) {
		t.Errorf("budget exceeded after concurrent writes: used %d > budget %d", usedBytes, 1*1024*1024)
	}
}

func TestEvictOvershoot_keepsNewestFile(t *testing.T) {
	dir := t.TempDir()
	s, _ := NewStore(StoreConfig{Dir: dir, TTL: time.Hour, BudgetMB: 1, CleanupInterval: time.Hour})
	defer s.Close()

	key1, _ := s.WriteRaw([]byte(`{"data":"small"}`))
	key2, err := s.WriteRaw([]byte(`{"data":"` + strings.Repeat("x", 900*1024) + `"}`))
	if err != nil {
		t.Fatalf("WriteRaw large: %v", err)
	}
	if _, err := os.Stat(filepath.Join(s.dir, key2+".json")); err != nil {
		t.Error("newest (large) file should be kept even if it exceeds budget alone")
	}
	_ = key1
}

func TestEvictIfNeeded_removesOldestWhenOverBudget(t *testing.T) {
	fakeClock := clock.NewFake()
	dir := t.TempDir()
	s, _ := NewStore(StoreConfig{Dir: dir, TTL: time.Hour, BudgetMB: 1, CleanupInterval: time.Hour, Clock: fakeClock})
	defer s.Close()

	large := []byte(`{"data":"` + strings.Repeat("x", 600*1024) + `"}`)
	key1, _ := s.WriteRaw(large)
	fakeClock.Advance(time.Millisecond)
	s.WriteRaw(large) //nolint:errcheck

	if _, err := os.Stat(filepath.Join(s.dir, key1+".json")); !os.IsNotExist(err) {
		t.Error("expected oldest file to be evicted when over budget")
	}
}

func TestEvictIfNeeded_zeroBudget_unlimited(t *testing.T) {
	dir := t.TempDir()
	s, _ := NewStore(StoreConfig{Dir: dir, TTL: time.Hour, BudgetMB: 0, CleanupInterval: time.Hour})
	defer s.Close()

	for range 3 {
		if _, err := s.WriteRaw([]byte(`{"n":1}`)); err != nil {
			t.Fatalf("WriteRaw: %v", err)
		}
	}
	count, _ := s.Stats()
	if count != 3 {
		t.Errorf("expected all 3 files retained (unlimited budget), got %d", count)
	}
}

func TestWriteRaw_concurrent(t *testing.T) {
	s := newStore(t)
	const n = 50
	for i, err := range concurrentWriteRaw(s, n) {
		if err != nil {
			t.Errorf("goroutine %d: WriteRaw error: %v", i, err)
		}
	}
	count, _ := s.Stats()
	if count != n {
		t.Errorf("expected %d files after concurrent writes, got %d", n, count)
	}
}

func TestReadRaw_readsWhatAKeyNames(t *testing.T) {
	s := newStore(t)
	testutil.WriteFile(t, filepath.Join(s.dir, "1750466675123_cafe.json"), `{"collided":true}`)
	key, err := s.WriteRaw([]byte(`{"stored":true}`))
	if err != nil {
		t.Fatalf("WriteRaw: %v", err)
	}
	for key, want := range map[string]string{
		key:                  `{"stored":true}`,
		"1750466675123_cafe": `{"collided":true}`,
	} {
		if got, err := s.ReadRaw(key); err != nil || string(got) != want {
			t.Errorf("ReadRaw(%q) = %s, %v; want %s", key, got, err, want)
		}
	}
}

func TestReadRaw_rejectsWhatIsNotAKeyBeforeOpeningIt(t *testing.T) {
	s := newStore(t)
	testutil.WriteFile(t, filepath.Join(s.dir, "notes.json"), `{"not":"a response"}`)
	testutil.WriteFile(t, filepath.Join(s.dir, "notes.txt"), "not a response")
	for _, key := range []string{
		"", "../1750466675123", "sub/1750466675123", "..", "1750466675123/..", "notes", "notes.json", "notes.txt", "1750466675123.json",
		"1750466675123_CAFE", "1750466675123_caf", "1750466675123.txt", "-1750466675123",
	} {
		if _, err := s.ReadRaw(key); !errors.Is(err, ErrInvalidKey) {
			t.Errorf("ReadRaw(%q) error = %v, want ErrInvalidKey", key, err)
		}
	}
}

func TestReadRaw_aSymlinkOutOfTheStoreIsRefused(t *testing.T) {
	s := newStore(t)
	secret := filepath.Join(t.TempDir(), "secret.json")
	testutil.WriteFile(t, secret, `{"secret":true}`)
	if err := os.Symlink(secret, filepath.Join(s.dir, "1750466675123.json")); err != nil {
		t.Fatal(err)
	}

	if got, err := s.ReadRaw("1750466675123"); !errors.Is(err, ErrOutsideStore) {
		t.Errorf("ReadRaw through a symlink out of the store = %s, %v; want ErrOutsideStore", got, err)
	}
}

func TestReadRaw_aMissingKeyIsNotFound(t *testing.T) {
	if _, err := newStore(t).ReadRaw("1750466675123"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("error = %v, want fs.ErrNotExist", err)
	}
}

func TestResolveWithin_rejectsResolverFailures(t *testing.T) {
	for _, failOn := range []string{"/store", "/store/1.json"} {
		cause := errors.New("resolution failed")
		_, err := resolveWithin(resolveWithinParams{
			Dir:  "/store",
			Path: "/store/1.json",
			Resolve: func(path string) (string, error) {
				if path == failOn {
					return "", cause
				}
				return path, nil
			},
		})
		if !errors.Is(err, ErrOutsideStore) || !errors.Is(err, cause) {
			t.Errorf("resolving %s fails: error = %v, want ErrOutsideStore wrapping the cause", failOn, err)
		}
	}
}
