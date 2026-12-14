//go:build test

package response

import (
	"encoding/json"
	"errors"
	"io/fs"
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
	}
	for _, name := range cases {
		if _, ok := parseTimestamp(name); ok {
			t.Errorf("expected false for %s", name)
		}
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
		key:                       `{"stored":true}`,
		key + ".json":             `{"stored":true}`,
		"1750466675123_cafe":      `{"collided":true}`,
		"1750466675123_cafe.json": `{"collided":true}`,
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
		"", "../1750466675123", "sub/1750466675123", "..", "1750466675123/..", "notes", "notes.json", "notes.txt",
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

func TestContainedPath_rejectsResolverFailures(t *testing.T) {
	for _, failOn := range []string{"/store", "/store/1.json"} {
		cause := errors.New("resolution failed")
		_, err := containedPath(containedPathParams{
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
