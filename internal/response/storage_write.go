package response

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/getfusi/mini/internal/fileio"
	"github.com/getfusi/mini/internal/randutil"
)

func (s *Store) WriteRaw(raw []byte) (string, error) {
	path, err := s.writeBytes(raw)
	if err != nil {
		return "", err
	}
	name := filepath.Base(path)
	return strings.TrimSuffix(name, filepath.Ext(name)), nil
}

func (s *Store) writeBytes(b []byte) (string, error) {
	base := s.newFileBase()
	path, err := s.createUniqueFile(base, b)
	if err != nil {
		return "", err
	}
	s.recordWrite(path, int64(len(b)))
	return path, nil
}

func (s *Store) recordWrite(path string, size int64) {
	s.mu.Lock()
	s.files = append(s.files, storedFile{path: path, size: size, expires: s.clock.Now().Add(s.ttl)})
	s.usedBytes += size
	toRemove := s.evictOvershoot()
	s.mu.Unlock()
	s.restoreRemoveFailed(toRemove)
}

func (s *Store) newFileBase() string {
	return fmt.Sprintf("%d", s.clock.Now().UnixMilli())
}

// keyPattern matches the names createUniqueFile makes.
var keyPattern = regexp.MustCompile(`^[0-9]+(_[0-9a-f]{4})?$`)

func (s *Store) createUniqueFile(base string, b []byte) (string, error) {
	const maxAttempts = 5
	for i := range maxAttempts {
		name := base
		if i > 0 {
			name = base + "_" + randutil.HexString(2)
		}
		path := filepath.Join(s.dir, name+".json")
		if err := fileio.CreateFile(path, b, 0o600); os.IsExist(err) {
			continue
		} else if err != nil {
			return "", fmt.Errorf("write response file: %w", err)
		}
		return path, nil
	}
	return "", fmt.Errorf("write response file: name collision for %s", base)
}
