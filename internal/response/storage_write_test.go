//go:build test

package response

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/testutil"
)

func TestWriteRaw_writesFile(t *testing.T) {
	s := newStore(t)
	key, err := s.WriteRaw([]byte(`{"raw":true,"items":["a","b"]}`))
	if err != nil {
		t.Fatalf("WriteRaw: %v", err)
	}
	path := filepath.Join(s.dir, key+".json")
	if _, err := os.Stat(path); err != nil {
		t.Errorf("raw file not written: %v", err)
	}
	data := testutil.ReadFile(t, path)
	if !json.Valid(data) {
		t.Errorf("raw file is not valid JSON: %s", data)
	}
}

func TestWriteRaw_filenameIsMilliseconds(t *testing.T) {
	s := newStore(t)
	key, err := s.WriteRaw([]byte(`{"key":"value"}`))
	if err != nil {
		t.Fatalf("WriteRaw: %v", err)
	}
	base := key
	if idx := strings.IndexByte(key, '_'); idx > 0 {
		base = key[:idx]
	}
	if len(base) != 13 {
		t.Errorf("expected 13-digit unix ms key, got %s", key)
	}
}

func TestWriteRaw_collisionUsesAnotherNameAndPreservesBothPayloads(t *testing.T) {
	s := newStore(t)
	base := s.newFileBase()
	firstPath := filepath.Join(s.dir, base+".json")
	testutil.WriteFile(t, firstPath, `{"existing":true}`)

	key, err := s.WriteRaw([]byte(`{"new":true}`))
	if err != nil {
		t.Fatalf("WriteRaw: %v", err)
	}
	if key == base {
		t.Fatalf("returned colliding key %q", key)
	}
	if got := string(testutil.ReadFile(t, firstPath)); got != `{"existing":true}` {
		t.Fatalf("existing payload = %q", got)
	}
	got, err := s.ReadRaw(key)
	if err != nil || string(got) != `{"new":true}` {
		t.Fatalf("ReadRaw(%q) = %q, %v; want the new payload", key, got, err)
	}
}

func TestWriteRaw_unwritableDir(t *testing.T) {
	dir := t.TempDir()
	s, _ := NewStore(StoreConfig{Dir: dir, TTL: 0, BudgetMB: 100, CleanupInterval: 0})
	os.Chmod(dir, 0o500)       //nolint:errcheck
	defer os.Chmod(dir, 0o700) //nolint:errcheck

	_, err := s.WriteRaw([]byte(`{"test":true}`))
	if err == nil {
		t.Error("expected error writing to unwritable dir")
	}
}

func TestWriteRaw_nonJSONPassesThrough(t *testing.T) {
	s := newStore(t)
	key, err := s.WriteRaw([]byte(`not json`))
	if err != nil {
		t.Fatalf("WriteRaw: %v", err)
	}
	data := testutil.ReadFile(t, filepath.Join(s.dir, key+".json"))
	if string(data) != "not json" {
		t.Errorf("expected passthrough for non-JSON, got: %s", data)
	}
}

func TestWriteRaw_storesTheBytesAsGiven(t *testing.T) {
	s := newStore(t)
	compact := []byte(`{"a":1,"id":9007199254740993,"b":[1,2,3]}`)
	key, err := s.WriteRaw(compact)
	if err != nil {
		t.Fatalf("WriteRaw: %v", err)
	}
	if data := testutil.ReadFile(t, filepath.Join(s.dir, key+".json")); string(data) != string(compact) {
		t.Errorf("stored %s, want the bytes as given: %s", data, compact)
	}
}

func TestParseTimestamp_validName(t *testing.T) {
	cases := []struct {
		name     string
		wantYear int
	}{
		{"1750466675123.json", 2025},
		{"1750466675123_cafe.json", 2025},
	}
	for _, tc := range cases {
		ts, ok := parseTimestamp(tc.name)
		if !ok {
			t.Errorf("%s: expected valid timestamp, got false", tc.name)
			continue
		}
		if ts.Year() != tc.wantYear {
			t.Errorf("%s: got year %d, want %d", tc.name, ts.Year(), tc.wantYear)
		}
	}
}

func TestParseTimestamp_invalidNames(t *testing.T) {
	cases := []string{
		"short.json",
		"notafilename.json",
		"nodash.json",
		"nohash_.json",
		"abc_deadbeef.json",
		"1750466675123.raw.json",
		"1700000000.json.bak",
		"1700000000.json",
		"20240101_backup.json",
		"+42.json",
	}
	for _, name := range cases {
		if _, ok := parseTimestamp(name); ok {
			t.Errorf("expected false for %s", name)
		}
	}
}
