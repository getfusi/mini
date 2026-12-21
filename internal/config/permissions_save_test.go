package config

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/testutil"
)

func saveHidden(dir string, hidden []string) ([]string, error) {
	saved, err := SaveServerPermissions(SavePermissionsParams{
		ConfigDir: dir, ServerName: "svc", NewTools: NewToolsVisible, Listed: hidden, Loaded: loadedFromFile(dir),
	})
	return saved.Hidden, err
}

func loadedFromFile(dir string) LoadedPermissions {
	sc, _, _ := LookupServer(dir, "svc") //nolint:errcheck // a file that won't load is refused before the check
	return LoadedPermissions{NewTools: sc.Permissions.NewToolsMode(), Listed: sc.Permissions.Listed()}
}

func TestSaveServerPermissions_replacesOnlyTheHiddenListAndKeepsComments(t *testing.T) {
	dir := t.TempDir()
	path := writeServerSource(t, dir, `# work account
command: mini
permissions:
  hidden: [old_tool]   # was noisy
projections:
  first: {exclude: [secret]}
`)

	saved, err := saveHidden(dir, []string{"drop", "Drop", "wipe"})

	sc := mustLoadServer(t, dir)
	if err != nil || !slices.Equal(saved, []string{"drop", "wipe"}) || !slices.Equal(sc.Permissions.Hidden, saved) {
		t.Fatalf(
			"saved %v (%v), file holds %+v; want [drop wipe], deduplicated case-insensitively",
			saved,
			err,
			sc.Permissions,
		)
	}
	file := string(testutil.ReadFile(t, path))
	if !strings.Contains(file, "# work account") || sc.Projections["first"] == nil || sc.Command != "mini" {
		t.Errorf("the rest of the file changed:\n%s", file)
	}
}

func TestSaveServerPermissions_anEmptyHiddenListRemovesThePermissionsBlock(t *testing.T) {
	dir := t.TempDir()
	path := writeServerSource(t, dir, "command: mini\npermissions:\n  hidden: [drop]\n")

	if _, err := saveHidden(dir, nil); err != nil {
		t.Fatal(err)
	}

	if file := string(testutil.ReadFile(t, path)); strings.Contains(file, "permissions") {
		t.Errorf("file after showing every tool:\n%s\nwant no permissions block", file)
	}
}

func TestSaveServerPermissions_refusesHiddenToolsItCannotEditSafely(t *testing.T) {
	for name, tc := range map[string]struct {
		file   string
		hidden []string
	}{
		"showing all would expose a list inherited through a merge key": {
			file: "base: &base\n  permissions: {hidden: [a]}\n<<: *base\ncommand: mini\npermissions: {hidden: [b]}\n",
		},
		"a list another key shares through an anchor": {
			file: "command: mini\npermissions:\n  hidden: &names [a]\nargs: *names\n", hidden: []string{"b"},
		},
		"a file that does not load": {file: "command: mini\npermissions: {hidden: 5}\n", hidden: []string{"b"}},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := writeServerSource(t, dir, tc.file)

			_, err := saveHidden(dir, tc.hidden)

			if err == nil {
				t.Fatal("save succeeded, want a refusal")
			}
			if got := string(testutil.ReadFile(t, path)); got != tc.file {
				t.Errorf("refused save changed the file:\n%s", got)
			}
		})
	}
}

func TestSaveServerPermissions_refusesAServerWithoutAFile(t *testing.T) {
	_, err := saveHidden(t.TempDir(), []string{"a"})

	if !errors.Is(err, os.ErrNotExist) {
		t.Errorf("save = %v, want not exist", err)
	}
}

func TestSaveServerPermissions_switchingModesReplacesOneListWithTheOther(t *testing.T) {
	dir := t.TempDir()
	path := writeServerSource(t, dir, "command: mini\npermissions:\n  hidden: [drop]\n")

	_, err := SaveServerPermissions(SavePermissionsParams{
		ConfigDir: dir, ServerName: "svc", NewTools: NewToolsHidden, Listed: []string{"keep", "Keep", "read"},
		Loaded: loadedFromFile(dir),
	})

	sc := mustLoadServer(t, dir)
	if err != nil || sc.Permissions.NewToolsMode() != NewToolsHidden ||
		!slices.Equal(sc.Permissions.Visible, []string{"keep", "read"}) || len(sc.Permissions.Hidden) != 0 {
		t.Fatalf("after saving new_tools: hidden (%v) the file holds %+v:\n%s\nwant visible [keep read] and no hidden",
			err, sc.Permissions, testutil.ReadFile(t, path))
	}

	if _, err = saveHidden(dir, []string{"drop"}); err != nil {
		t.Fatal(err)
	}
	file := string(testutil.ReadFile(t, path))
	sc = mustLoadServer(t, dir)
	if strings.Contains(file, "new_tools") || strings.Contains(file, "visible") ||
		!slices.Equal(sc.Permissions.Hidden, []string{"drop"}) {
		t.Errorf("after switching back the file is:\n%s\nwant only hidden: [drop], with no new_tools or visible", file)
	}
}

func TestSaveServerPermissions_anEmptyAllowListKeepsTheMode(t *testing.T) {
	dir := t.TempDir()
	writeServerSource(t, dir, "command: mini\n")

	_, err := SaveServerPermissions(SavePermissionsParams{
		ConfigDir: dir, ServerName: "svc", NewTools: NewToolsHidden, Loaded: loadedFromFile(dir),
	})

	if sc := mustLoadServer(t, dir); err != nil || !sc.Permissions.Hides("anything") {
		t.Errorf(
			"after saving new_tools: hidden with no tools (%v), permissions %+v hide nothing; want every tool hidden",
			err,
			sc.Permissions,
		)
	}
}

func TestSaveServerPermissions_refusesAnUnknownMode(t *testing.T) {
	dir := t.TempDir()
	path := writeServerSource(t, dir, "command: mini\n")

	_, err := SaveServerPermissions(SavePermissionsParams{ConfigDir: dir, ServerName: "svc", NewTools: "off"})

	if err == nil || string(testutil.ReadFile(t, path)) != "command: mini\n" {
		t.Errorf("save with new_tools off = %v, want a refusal and an unchanged file", err)
	}
}

func TestSaveServerPermissions_checksTheFileAgainstWhatTheCallerLoaded(t *testing.T) {
	dir := t.TempDir()
	writeServerSource(t, dir, "command: mini\npermissions:\n  hidden: [Alpha, beta]\n")
	save := func(loaded []string) error {
		_, err := SaveServerPermissions(SavePermissionsParams{
			ConfigDir: dir, ServerName: "svc", NewTools: NewToolsVisible, Listed: []string{"gamma"},
			Loaded: LoadedPermissions{NewTools: NewToolsVisible, Listed: loaded},
		})
		return err
	}

	if err := save([]string{"alpha"}); !errors.Is(err, ErrPermissionsChanged) {
		t.Fatalf("save over a file with another name = %v, want ErrPermissionsChanged", err)
	}
	if err := save([]string{"BETA", "alpha"}); err != nil {
		t.Errorf("save over the same names in another order and case = %v, want it saved", err)
	}
}
