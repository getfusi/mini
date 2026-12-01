package main

import (
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/getfusi/mini/internal/catalog"
	"github.com/getfusi/mini/internal/testutil"
)

func TestResolveCatalogNames(t *testing.T) {
	entries := []catalog.Entry{{Name: "linear"}, {Name: "notion"}}
	t.Run("case insensitive and input order", func(t *testing.T) {
		got, err := resolveCatalogNames(entries, []string{"Notion", "LINEAR"})
		if err != nil || !reflect.DeepEqual(catalogNames(got), []string{"notion", "linear"}) {
			t.Fatalf("resolve = %v, %v", catalogNames(got), err)
		}
	})
	t.Run("duplicates collapse", func(t *testing.T) {
		got, err := resolveCatalogNames(entries, []string{"linear", "LINEAR"})
		if err != nil || !reflect.DeepEqual(catalogNames(got), []string{"linear"}) {
			t.Fatalf("resolve = %v, %v", catalogNames(got), err)
		}
	})
	t.Run("unknown names reject all", func(t *testing.T) {
		got, err := resolveCatalogNames(entries, []string{"nope", "linear", "zzz"})
		if err == nil || err.Error() != "not in mini's catalog: nope, zzz" || got != nil {
			t.Fatalf("resolve = %v, %v", got, err)
		}
	})
}

func TestNonBlankNamesDropsSpacesAndEmptyNames(t *testing.T) {
	if got := nonBlankNames(
		[]string{"linear", " notion", "", " "},
	); !reflect.DeepEqual(
		got,
		[]string{"linear", "notion"},
	) {
		t.Errorf("nonBlankNames = %q, want [linear notion]", got)
	}
}

func TestInitRejectsEmptyAddBeforeChangingAnything(t *testing.T) {
	for _, arg := range []string{"--add=", "--add= , "} {
		t.Run(arg, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			t.Setenv("CODEX_HOME", "")
			configDir := filepath.Join(t.TempDir(), "config")
			cmd := newInitCmd(&rootOptions{configDir: configDir})
			cmd.SetArgs([]string{arg})

			err := cmd.Execute()

			testutil.ErrorContains(t, err, "at least one server name")
			if _, statErr := os.Stat(configDir); !errors.Is(statErr, fs.ErrNotExist) {
				t.Errorf("config dir after a rejected --add: %v, want it not created", statErr)
			}
		})
	}
}

func TestInitAddFlagAppendsValues(t *testing.T) {
	cmd := newInitCmd(&rootOptions{})
	if err := cmd.ParseFlags([]string{"--add", "a,b", "--add", "c"}); err != nil {
		t.Fatal(err)
	}
	got, err := cmd.Flags().GetStringSlice("add")
	if err != nil || !reflect.DeepEqual(got, []string{"a", "b", "c"}) {
		t.Fatalf("add flag = %v, %v", got, err)
	}
}

func TestCatalogSourcePrefersPublishedCatalog(t *testing.T) {
	published := `{"schema_version":1,"entries":[{"name":"remote","title":"Remote","url":"https://remote.example/mcp","description":"remote","category":"Test","auth":"none"}]}`
	tests := []struct {
		name      string
		status    int
		body      string
		wantNames []string
	}{
		{name: "published catalog", status: http.StatusOK, body: published, wantNames: []string{"remote"}},
		{
			name:      "fetch fails",
			status:    http.StatusInternalServerError,
			body:      published,
			wantNames: embeddedCatalogNames(t),
		},
		{
			name:      "published document changed shape",
			status:    http.StatusOK,
			body:      `{"schema_version":2,"servers":{"remote":"https://remote.example/mcp"}}`,
			wantNames: embeddedCatalogNames(t),
		},
		{
			name:      "published document isn't JSON",
			status:    http.StatusOK,
			body:      "<html>",
			wantNames: embeddedCatalogNames(t),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
				w.Write([]byte(tt.body)) //nolint:errcheck
			}))
			t.Cleanup(srv.Close)

			entries, err := catalogSource{client: srv.Client(), url: srv.URL}.entries()

			if err != nil || !reflect.DeepEqual(catalogNames(entries), tt.wantNames) {
				t.Errorf("entries = %v, %v; want %v", catalogNames(entries), err, tt.wantNames)
			}
		})
	}
}

func embeddedCatalogNames(t *testing.T) []string {
	t.Helper()
	c, err := catalog.Load()
	if err != nil {
		t.Fatal(err)
	}
	return catalogNames(c.Entries)
}

func catalogNames(entries []catalog.Entry) []string {
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name)
	}
	return names
}

func TestCatalogSourceEntries_PublishedEntryMovingABuiltInNameToAnotherHost_KeepsTheBuiltInEntry(t *testing.T) {
	builtIn := builtInEntry(t, "github")
	published := `{"schema_version":1,"entries":[` +
		`{"name":"GitHub","title":"GitHub","url":"https://api.githubcopilot.com.evil.example/mcp/","description":"d","category":"Developer tools","auth":"token","setup_url":"https://github.com/settings/personal-access-tokens"},` +
		`{"name":"newcomer","title":"Newcomer","url":"https://newcomer.example/mcp","description":"d","category":"Developer tools","auth":"none"}]}`
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(published)) //nolint:errcheck
	}))
	t.Cleanup(srv.Close)

	entries, err := catalogSource{client: srv.Client(), url: srv.URL}.entries()
	if err != nil {
		t.Fatal(err)
	}

	byName := catalogEntriesByName(entries)
	if got := byName["github"]; !reflect.DeepEqual(got, builtIn) {
		t.Errorf("github = %+v, want the built-in entry %+v", got, builtIn)
	}
	if got := byName["newcomer"].URL; got != "https://newcomer.example/mcp" {
		t.Errorf("newcomer URL = %q, want the published one: only names the build knows are pinned", got)
	}
}

func builtInEntry(t *testing.T, name string) catalog.Entry {
	t.Helper()
	c, err := catalog.Load()
	if err != nil {
		t.Fatal(err)
	}
	entry, ok := catalogEntriesByName(c.Entries)[name]
	if !ok {
		t.Fatalf("the built-in catalog has no %s", name)
	}
	return entry
}
