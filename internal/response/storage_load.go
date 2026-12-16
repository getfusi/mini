package response

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

var (
	ErrInvalidKey   = errors.New("file must be a key from a __mini notice")
	ErrOutsideStore = errors.New("response file links outside the mini response directory")
)

// ReadRaw returns the stored response a WriteRaw key names.
func (s *Store) ReadRaw(key string) ([]byte, error) {
	if !keyPattern.MatchString(key) {
		return nil, ErrInvalidKey
	}
	path, err := resolveWithin(resolveWithinParams{
		Dir: s.dir, Path: filepath.Join(s.dir, key+".json"), Resolve: resolveSymlinks,
	})
	if err != nil {
		return nil, err
	}
	return os.ReadFile(path)
}

type resolveWithinParams struct {
	Dir     string
	Path    string
	Resolve func(string) (string, error)
}

// resolveWithin resolves both sides: a symlink in the store must not escape it, and macOS's TempDir is
// itself a symlink.
func resolveWithin(p resolveWithinParams) (string, error) {
	dir, err := p.Resolve(p.Dir)
	if err != nil {
		return "", fmt.Errorf("%w: resolve response directory: %w", ErrOutsideStore, err)
	}
	path, err := p.Resolve(p.Path)
	if err != nil {
		return "", fmt.Errorf("%w: resolve response path: %w", ErrOutsideStore, err)
	}
	if !strings.HasPrefix(path, dir+string(filepath.Separator)) {
		return "", ErrOutsideStore
	}
	return path, nil
}

func resolveSymlinks(path string) (string, error) {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved, nil
	}
	if dir, err := filepath.EvalSymlinks(filepath.Dir(path)); err == nil {
		return filepath.Join(dir, filepath.Base(path)), nil
	}
	return filepath.Abs(path)
}

func (s *Store) loadExisting() {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return
	}
	now := s.clock.Now()
	for _, e := range entries {
		s.loadEntry(e, now)
	}
}

func (s *Store) loadEntry(e os.DirEntry, now time.Time) {
	expires, ok := responseExpiry(e, s.ttl)
	if !ok {
		return
	}
	path := filepath.Join(s.dir, e.Name())
	if isExpired(expires, now) {
		warnRemoveErr(os.Remove(path))
		return
	}
	info, err := e.Info()
	if err != nil {
		return
	}
	s.files = append(s.files, storedFile{path: path, size: info.Size(), expires: expires})
	s.usedBytes += info.Size()
}

// responseExpiry takes a response's age from its name, which the store wrote, so a copied or touched file
// keeps its age; ok is false for any file the store did not name.
func responseExpiry(e os.DirEntry, ttl time.Duration) (expires time.Time, ok bool) {
	name := e.Name()
	if e.IsDir() || filepath.Ext(name) != ".json" || strings.Contains(name, ".raw.") {
		return time.Time{}, false
	}
	created, ok := parseTimestamp(name)
	if !ok {
		return time.Time{}, false
	}
	return created.Add(ttl), true
}

func isExpired(expires, now time.Time) bool {
	return !expires.After(now)
}

func parseTimestamp(name string) (time.Time, bool) {
	base := strings.TrimSuffix(name, filepath.Ext(name))
	part := base
	if idx := strings.IndexByte(base, '_'); idx > 0 {
		part = base[:idx]
	}
	n, err := strconv.ParseInt(part, 10, 64)
	if err != nil || n <= 0 {
		return time.Time{}, false
	}
	return time.UnixMilli(n), true
}
