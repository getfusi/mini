package response

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	ErrInvalidKey   = errors.New("file must be a key from a __mini notice")
	ErrOutsideStore = errors.New("path must be within mini response directory")
)

var responseKey = regexp.MustCompile(`^[0-9]+(_[0-9a-f]{4})?$`)

// ReadRaw returns the stored response a WriteRaw key names. The key may carry its .json extension.
func (s *Store) ReadRaw(key string) ([]byte, error) {
	key = strings.TrimSuffix(key, ".json")
	if !responseKey.MatchString(key) {
		return nil, ErrInvalidKey
	}
	path, err := containedPath(containedPathParams{
		Dir: s.dir, Path: filepath.Join(s.dir, key+".json"), Resolve: resolveSymlinks,
	})
	if err != nil {
		return nil, err
	}
	return os.ReadFile(path)
}

type containedPathParams struct {
	Dir     string
	Path    string
	Resolve func(string) (string, error)
}

// containedPath resolves both sides: a symlink in the store must not escape it, and macOS's TempDir is
// itself a symlink.
func containedPath(p containedPathParams) (string, error) {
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
	name := e.Name()
	if e.IsDir() || filepath.Ext(name) != ".json" || strings.Contains(name, ".raw.") {
		return
	}
	created, ok := parseTimestamp(name)
	if !ok {
		return
	}
	s.storeEntryIfFresh(storeEntryParams{entry: e, name: name, created: created, now: now})
}

type storeEntryParams struct {
	entry   os.DirEntry
	name    string
	created time.Time
	now     time.Time
}

func (s *Store) storeEntryIfFresh(p storeEntryParams) {
	path := filepath.Join(s.dir, p.name)
	expires := p.created.Add(s.ttl)
	if expires.Before(p.now) {
		warnRemoveErr(os.Remove(path))
		return
	}
	info, err := p.entry.Info()
	if err != nil {
		return
	}
	s.files = append(s.files, storedFile{path: path, size: info.Size(), expires: expires})
	s.usedBytes += info.Size()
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
