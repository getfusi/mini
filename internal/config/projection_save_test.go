package config

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/testutil"
)

func TestEditServerFile_changesOnlyWhatDiffersFromTheFile(t *testing.T) {
	dir := t.TempDir()
	path := writeServerSource(t, dir, `# work token, not personal
command: mini

env: ["TOKEN=${TOKEN}"]
custom: keep
permissions:
  tools: {drop: disabled}   # too risky
projections:
  first:
    exclude: [secret]
    alias: public_first
  second: {include_only: [id]}   # keep ids
`)
	before := mustLoadServer(t, dir)

	want := &ProjectionConfig{Alias: "public_first", Exclude: []string{"hidden"}}
	saved, err := EditServerFile(dir, "svc", func(current *ServerConfig) (ServerFileChange, error) {
		return ServerFileChange{
			Permissions: &PermissionsConfig{Tools: map[string]Permission{"drop": "disabled"}},
			Projections: map[string]*ProjectionConfig{"first": want, "second": current.Projections["second"]},
		}, nil
	})

	if err != nil || !reflect.DeepEqual(saved.Projections["first"], want) {
		t.Fatalf("saved = %+v, %v; want first = %+v", saved, err, want)
	}
	after := mustLoadServer(t, dir)
	if !reflect.DeepEqual(after.Projections["first"], want) {
		t.Errorf("loaded first = %+v, want %+v", after.Projections["first"], want)
	}
	before.Projections, after.Projections = nil, nil
	if !reflect.DeepEqual(after, before) {
		t.Errorf("the save changed settings outside first:\nbefore %+v\nafter  %+v", before, after)
	}
	data := string(testutil.ReadFile(t, path))
	for _, kept := range []string{"# work token, not personal", "custom: keep", "# too risky", "# keep ids", "include_only: [id]"} {
		if !strings.Contains(data, kept) {
			t.Errorf("saved file lost %q:\n%s", kept, data)
		}
	}
}

func TestEditServerFile_rules(t *testing.T) {
	cases := []struct {
		name      string
		file      string
		requested *ProjectionConfig
		want      map[string]*ProjectionConfig
	}{
		{
			name:      "a new rule is added to a file without projections",
			file:      "command: mini\n",
			requested: &ProjectionConfig{Exclude: []string{"secret"}},
			want:      map[string]*ProjectionConfig{"first": {Exclude: []string{"secret"}}},
		},
		{
			name: "deleting an aliased rule deletes its alias too",
			file: "command: mini\nprojections:\n  first: {alias: public_first, exclude: [secret]}\n  second: {exclude: [private]}\n",
			want: map[string]*ProjectionConfig{
				"second": {Exclude: []string{"private"}},
			},
		},
		{
			name: "deleting the last rule removes it",
			file: "command: mini\nprojections:\n  first: {exclude: [secret]}\n",
		},
		{
			name: "empty lists and maps save as no restriction",
			file: "command: mini\nprojections:\n  first: {include_only: [id], array_limits: {items: 5}}\n",
			requested: &ProjectionConfig{
				IncludeOnly: []string{},
				ArrayLimits: map[string]int{},
				Exclude:     []string{"secret"},
			},
			want: map[string]*ProjectionConfig{"first": {Exclude: []string{"secret"}}},
		},
		{
			name:      "projections written as an alias of this rule alone become a block of their own",
			file:      "command: mini\nrules: &rules {first: {exclude: [secret]}}\nprojections: *rules\n",
			requested: &ProjectionConfig{IncludeOnly: []string{"id"}},
			want:      map[string]*ProjectionConfig{"first": {IncludeOnly: []string{"id"}}},
		},
		{
			name:      "a rule merged into projections is replaced by one of its own",
			file:      "command: mini\nrules: &rules\n  first: {alias: public_first, exclude: [secret]}\nprojections:\n  <<: *rules\n",
			requested: &ProjectionConfig{Exclude: []string{"hidden"}},
			want:      map[string]*ProjectionConfig{"first": {Exclude: []string{"hidden"}}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeServerSource(t, dir, tc.file)

			saved, err := saveProjection(dir, "first", tc.requested)
			if err != nil {
				t.Fatalf("save: %v", err)
			}
			if !reflect.DeepEqual(saved, tc.want["first"]) {
				t.Errorf("saved = %+v, want %+v", saved, tc.want["first"])
			}
			if got := mustLoadServer(
				t,
				dir,
			).Projections; len(got)+len(tc.want) > 0 &&
				!reflect.DeepEqual(got, tc.want) {
				t.Errorf("loaded projections = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestEditServerFile_refusesFilesItCannotEditSafely(t *testing.T) {
	cases := []struct {
		name     string
		file     string
		deleting bool
	}{
		{name: "a file that does not load", file: "command: mini\nprojections:\n  first: {include_only: 5}\n"},
		{name: "a second YAML document", file: "command: mini\n---\ncommand: other\n"},
		{name: "a malformed trailing document", file: "command: mini\n---\nprivate: [broken\n"},
		{
			name: "projections inherited through a merge key",
			file: "base: &base\n  projections: {other: {exclude: [secret]}}\n<<: *base\ncommand: mini\n",
		},
		{
			name: "projections written as an alias that also holds other rules",
			file: "command: mini\nrules: &rules {first: {exclude: [secret]}, other: {exclude: [private]}}\nprojections: *rules\n",
		},
		{
			name: "a rule another tool shares through an anchor",
			file: "command: mini\nprojections:\n  first: &rule {exclude: [secret]}\n  other: *rule\n",
		},
		{
			name:     "a deletion that would expose an inherited rule",
			deleting: true,
			file:     "command: mini\nbase: &base\n  projections: {first: {exclude: [inherited]}}\n<<: *base\nprojections: {first: {exclude: [direct]}}\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := writeServerSource(t, dir, tc.file)
			requested := &ProjectionConfig{IncludeOnly: []string{"id"}}
			if tc.deleting {
				requested = nil
			}

			_, err := saveProjection(dir, "first", requested)

			if err == nil {
				t.Fatal("save succeeded, want a refusal")
			}
			if got := string(testutil.ReadFile(t, path)); got != tc.file {
				t.Errorf("refused save changed the file:\n%s", got)
			}
		})
	}
}

func TestEditServerFile_refusesAServerWithoutAFile(t *testing.T) {
	dir := t.TempDir()

	_, err := saveProjection(dir, "first", &ProjectionConfig{})

	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("save = %v, want not exist", err)
	}
	if _, err := os.Stat(ServerPath(dir, "svc")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("save created the server file: %v", err)
	}
}

func TestEditServerFile_writesThroughASymlinkAndKeepsTheFileMode(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(t.TempDir(), "server.yaml")
	testutil.WriteFile(t, target, "command: echo\n")
	if err := os.Chmod(target, 0o640); err != nil {
		t.Fatal(err)
	}
	path := ServerPath(dir, "svc")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}

	if _, err := saveProjection(dir, "first", &ProjectionConfig{Exclude: []string{"secret"}}); err != nil {
		t.Fatal(err)
	}

	if link, err := os.Lstat(path); err != nil || link.Mode()&os.ModeSymlink == 0 {
		t.Errorf("server path is no longer a symlink: %v, %v", link, err)
	}
	if info, err := os.Stat(target); err != nil || info.Mode().Perm() != 0o640 {
		t.Errorf("target mode = %v, %v; want 0640", info, err)
	}
	if mustLoadServer(t, dir).Projections["first"] == nil {
		t.Error("the saved rule did not reach the symlink's target")
	}
}

func TestEditServerFile_leavesTheFileAloneWhenTheRuleIsTheSame(t *testing.T) {
	dir := t.TempDir()
	original := "command: echo\n\nprojections:\n  first: {alias: items, exclude: [secret]}   # hand-written\n"
	path := writeServerSource(t, dir, original)
	want := &ProjectionConfig{Alias: "items", Exclude: []string{"secret"}}

	saved, err := saveProjection(dir, "first", want)

	if err != nil || !reflect.DeepEqual(saved, want) {
		t.Fatalf("saved = %+v, %v; want %+v", saved, err, want)
	}
	if after := string(testutil.ReadFile(t, path)); after != original {
		t.Errorf("file was rewritten:\n%s", after)
	}
}

func TestEditServerFile_savesNothingWhenOneOfItsChangesCannotBeMade(t *testing.T) {
	dir := t.TempDir()
	original := "command: mini\nprojections:\n  first: &rule {exclude: [secret]}\n  other: *rule\n"
	path := writeServerSource(t, dir, original)

	_, err := EditServerFile(dir, "svc", func(*ServerConfig) (ServerFileChange, error) {
		return ServerFileChange{
			Permissions: &PermissionsConfig{Tools: map[string]Permission{"first": "disabled"}},
			Projections: map[string]*ProjectionConfig{"first": {IncludeOnly: []string{"id"}}},
		}, nil
	})

	if got := string(testutil.ReadFile(t, path)); err == nil || got != original {
		t.Errorf("err = %v, file =\n%s\nwant a refusal and the file untouched", err, got)
	}
}

func TestEditServerFile_savesRulesThatShareAnAnchorWhenOneRequestReplacesBoth(t *testing.T) {
	shared := &ProjectionConfig{Exclude: []string{"secret"}}
	replaced := &ProjectionConfig{IncludeOnly: []string{"id"}}
	cases := map[string]map[string]*ProjectionConfig{
		"both get a new rule":                {"first": replaced, "other": {Exclude: []string{"body"}}},
		"one is sent back as it was":         {"first": replaced, "other": shared},
		"the one with the anchor is removed": {"first": nil, "other": replaced},
	}
	for name, rules := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := writeServerSource(t, dir, "# mine\ncommand: mini\nprojections:\n"+
				"  first: &rule {exclude: [secret]}\n  other: *rule\n  third: {exclude: [x]} # kept\n")

			_, err := EditServerFile(dir, "svc", func(*ServerConfig) (ServerFileChange, error) {
				return ServerFileChange{
					Permissions: &PermissionsConfig{
						Tools: map[string]Permission{"drop": "disabled"},
					},
					Projections: rules,
				}, nil
			})
			if err != nil {
				t.Fatal(err)
			}

			got := mustLoadServer(t, dir)
			for tool, want := range rules {
				if !reflect.DeepEqual(got.Projections[tool], want) {
					t.Errorf("%s = %+v, want %+v", tool, got.Projections[tool], want)
				}
			}
			file := string(testutil.ReadFile(t, path))
			if got.Permissions.Enables("drop") || !strings.Contains(file, "# mine") ||
				!strings.Contains(file, "third: {exclude: [x]} # kept") {
				t.Errorf("file =\n%s\nwant drop disabled and the rest as it was", file)
			}
		})
	}
}

func saveProjection(dir, tool string, rule *ProjectionConfig) (*ProjectionConfig, error) {
	saved, err := EditServerFile(dir, "svc", func(*ServerConfig) (ServerFileChange, error) {
		return ServerFileChange{Projections: map[string]*ProjectionConfig{tool: rule}}, nil
	})
	if err != nil {
		return nil, err
	}
	return saved.Projections[tool], nil
}

func writeServerSource(t *testing.T, dir, content string) string {
	t.Helper()
	path := ServerPath(dir, "svc")
	testutil.WriteFile(t, path, content)
	return path
}

func mustLoadServer(t *testing.T, dir string) ServerConfig {
	t.Helper()
	sc, err := LoadServer(dir, "svc")
	if err != nil {
		t.Fatalf("LoadServer: %v", err)
	}
	return sc
}
