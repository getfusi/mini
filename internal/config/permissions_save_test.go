package config

import (
	"testing"

	"github.com/getfusi/mini/internal/testutil"
)

func savePermissions(dir string, update PermissionsUpdate) error {
	_, err := EditServerFile(dir, "svc", func(current *ServerConfig) (ServerFileChange, error) {
		updated := current.Permissions.Updated(update)
		return ServerFileChange{Permissions: &updated}, nil
	})
	return err
}

func TestEditServerFile_changesOnlyTheNamedPermissionsAndKeepsEveryComment(t *testing.T) {
	dir := t.TempDir()
	path := writeServerSource(t, dir, `# work account
command: mini
permissions:
    # new ones need a look first
    new_tools: disabled
    tools:
        # reading is safe
        list_issues: enabled # used daily
        delete_issue: disabled # never
        retired: enabled # may come back
projections:
    list_issues: {exclude: [url]}
`)

	err := savePermissions(dir, PermissionsUpdate{
		NewTools:    "enabled",
		Tools:       map[string]Permission{"list_issues": "disabled", "create_issue": "enabled"},
		ServerTools: []string{"list_issues", "create_issue", "delete_issue"},
	})
	if err != nil {
		t.Fatal(err)
	}

	want := `# work account
command: mini
permissions:
    # new ones need a look first
    new_tools: enabled
    tools:
        # reading is safe
        list_issues: disabled # used daily
        delete_issue: disabled # never
        retired: enabled # may come back
        create_issue: enabled
projections:
    list_issues: {exclude: [url]}
`
	if got := string(testutil.ReadFile(t, path)); got != want {
		t.Errorf("file =\n%s\nwant\n%s", got, want)
	}
}

func TestEditServerFile_removingTheLastLineRemovesThePermissionsBlock(t *testing.T) {
	dir := t.TempDir()
	path := writeServerSource(t, dir, "command: mini\npermissions:\n  tools: {retired: disabled}\n")

	if err := savePermissions(dir, PermissionsUpdate{Remove: []string{"retired"}}); err != nil {
		t.Fatal(err)
	}

	if got := string(testutil.ReadFile(t, path)); got != "command: mini\n" {
		t.Errorf("file =\n%s\nwant no permissions block", got)
	}
}

func TestEditServerFile_refusesPermissionsItCannotEditSafely(t *testing.T) {
	cases := map[string]struct {
		file   string
		update PermissionsUpdate
	}{
		"removing a line would uncover one inherited through a merge key": {
			"base: &base\n  permissions: {tools: {a: disabled}}\n<<: *base\ncommand: mini\n" +
				"permissions: {tools: {b: disabled}}\n",
			PermissionsUpdate{Remove: []string{"b"}},
		},
		"tools another key shares through an anchor": {
			"command: mini\npermissions:\n  tools: &t {a: disabled}\nheaders: *t\n",
			PermissionsUpdate{Tools: map[string]Permission{"b": "disabled"}},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := writeServerSource(t, dir, tc.file)

			err := savePermissions(dir, tc.update)

			if got := string(testutil.ReadFile(t, path)); err == nil || got != tc.file {
				t.Errorf("err = %v, file =\n%s\nwant a refusal and the file untouched", err, got)
			}
		})
	}
}
