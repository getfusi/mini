package tui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/getfusi/mini/internal/catalog"
	"github.com/getfusi/mini/internal/testutil"
)

// loginSavingTo logs in by writing a token where the run says to, or fails when saves is false.
func loginSavingTo(t *testing.T, saves bool) func(context.Context, string, string) (Login, error) {
	return func(_ context.Context, dir, name string) (Login, error) {
		wait := func() error {
			if !saves {
				return errors.New("access was denied")
			}
			testutil.WriteFile(t, filepath.Join(dir, "internal", name+".token.json"), `{"access_token":"tok"}`)
			return nil
		}
		return Login{URL: "https://auth.example/" + name, Wait: wait}, nil
	}
}

func TestRun_aLoginToAServerTheRunAddsSavesItToMiniAtOnce(t *testing.T) {
	configDir := t.TempDir()
	var savedDuringRun []string
	program := func(m tea.Model) error {
		// Tick linear, leave Catalog, log in to linear.
		pressing("space", "tab", "enter", "enter")(m)
		savedDuringRun = writtenNames(t, configDir)
		for _, key := range []string{"tab", "enter", "enter"} {
			deliver(m, pressKey(m, key))
		}
		return nil
	}
	c := catalog.Catalog{Entries: []catalog.Entry{oauthEntry("linear")}}
	out, err := Run(Params{
		Setup: setupFor(configDir), LoadCatalog: fromCatalog(c), StartLogin: loginSavingTo(t, true), Program: program,
	})
	if err != nil || !out.Saved {
		t.Fatalf("Run = %+v, %v; want it finished", out, err)
	}
	if !slices.Equal(savedDuringRun, []string{"linear"}) {
		t.Errorf(
			"servers in mini after the login = %v, want linear, so mini's login can show its tools",
			savedDuringRun,
		)
	}
	if !slices.Equal(out.Report.Added, []string{"linear"}) {
		t.Errorf("Added = %v, want linear", out.Report.Added)
	}
	if _, err := os.Stat(filepath.Join(configDir, "internal", "linear.token.json")); err != nil {
		t.Errorf("linear's token after finishing: %v, want it saved in mini", err)
	}
}

func TestRun_quittingKeepsOnlyTheServersSignedInTo(t *testing.T) {
	for _, tc := range []struct {
		name     string
		saves    bool
		wantKept []string
	}{
		{name: "a finished login keeps its server", saves: true, wantKept: []string{"linear"}},
		{name: "a failed login doesn't", saves: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			configDir := t.TempDir()
			c := catalog.Catalog{Entries: []catalog.Entry{oauthEntry("linear")}}

			out, err := Run(Params{
				Setup: setupFor(configDir), LoadCatalog: fromCatalog(c), StartLogin: loginSavingTo(t, tc.saves),
				Program: pressing("space", "tab", "enter", "enter", "ctrl+c"),
			})

			if err != nil || out.Saved || !slices.Equal(out.Kept, tc.wantKept) {
				t.Errorf("Run = %+v, %v; want a quit keeping %v", out, err, tc.wantKept)
			}
			if got := writtenNames(t, configDir); len(got) != len(tc.wantKept) {
				t.Errorf("servers in mini after quitting = %v, want %v", got, tc.wantKept)
			}
		})
	}
}
