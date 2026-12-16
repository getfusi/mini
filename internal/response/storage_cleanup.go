package response

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"
)

// RemoveExpired works without a Store, which would create and chmod cfg.Dir and start a sweep. response_dir may
// be a folder shared with other files, so it touches only files the store named.
func RemoveExpired(cfg StoreConfig, now time.Time) (removed int, freed int64, err error) {
	entries, err := os.ReadDir(cfg.Dir)
	if os.IsNotExist(err) {
		return 0, 0, nil
	}
	if err != nil {
		return 0, 0, err
	}
	return removeExpiredEntries(cfg, entries, now)
}

func removeExpiredEntries(cfg StoreConfig, entries []os.DirEntry, now time.Time) (removed int, freed int64, err error) {
	var errs []error
	for _, e := range entries {
		expires, ok := responseExpiry(e, cfg.TTL)
		if !ok || !isExpired(expires, now) {
			continue
		}
		size, gone, err := removeResponseFile(cfg.Dir, e)
		errs = append(errs, err)
		if gone {
			removed++
			freed += size
		}
	}
	return removed, freed, errors.Join(errs...)
}

func removeResponseFile(dir string, e os.DirEntry) (size int64, removed bool, err error) {
	info, err := e.Info()
	if os.IsNotExist(err) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("read response %q: %w", e.Name(), withoutPath(err))
	}
	err = os.Remove(filepath.Join(dir, e.Name()))
	if os.IsNotExist(err) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("remove response %q: %w", e.Name(), withoutPath(err))
	}
	return info.Size(), true, nil
}

func withoutPath(err error) error {
	var pathErr *os.PathError
	if errors.As(err, &pathErr) {
		return pathErr.Err
	}
	return err
}

func (s *Store) cleanupLoop(interval time.Duration, afterEvict func()) {
	for {
		t := s.clock.NewTimer(interval)
		select {
		case <-t.Chan():
			s.evictExpired()
			if afterEvict != nil {
				afterEvict()
			}
		case <-s.done:
			t.Stop()
			return
		}
	}
}

func (s *Store) evictExpired() {
	s.mu.Lock()
	kept, toRemove := partitionByExpiry(s.files, s.clock.Now())
	for _, f := range toRemove {
		s.usedBytes -= f.size
	}
	s.files = kept
	s.mu.Unlock()
	s.restoreRemoveFailed(toRemove)
}

func partitionByExpiry(files []storedFile, now time.Time) (kept, expired []storedFile) {
	kept = files[:0]
	for _, f := range files {
		if isExpired(f.expires, now) {
			expired = append(expired, f)
		} else {
			kept = append(kept, f)
		}
	}
	return
}

// Must be called with s.mu held. Returns the removed entries so the caller can
// delete the files after releasing the lock (file I/O must not run under the mutex).
// Keeps at least one file (the one just written) even if the budget is tight.
func (s *Store) evictOvershoot() []storedFile {
	if s.budgetBytes == 0 || s.usedBytes <= s.budgetBytes {
		return nil
	}
	var out []storedFile
	for s.usedBytes > s.budgetBytes && len(s.files) > 1 {
		out = append(out, s.files[0])
		s.usedBytes -= s.files[0].size
		s.files = s.files[1:]
	}
	return out
}

func (s *Store) restoreRemoveFailed(files []storedFile) {
	failed := collectRemoveFailed(files)
	if len(failed) == 0 {
		return
	}
	s.mu.Lock()
	for _, f := range failed {
		s.usedBytes += f.size
	}
	s.files = append(failed, s.files...)
	s.mu.Unlock()
}

func collectRemoveFailed(files []storedFile) []storedFile {
	var failed []storedFile
	for _, f := range files {
		if warnRemoveErr(os.Remove(f.path)) {
			failed = append(failed, f)
		}
	}
	return failed
}

func warnRemoveErr(err error) bool {
	if err == nil || os.IsNotExist(err) {
		return false
	}
	slog.Default().Warn("response store: remove file failed", "err", err)
	return true
}
