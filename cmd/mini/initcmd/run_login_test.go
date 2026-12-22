//go:build test

package initcmd

import (
	"context"
	"slices"
	"strings"
	"testing"

	"golang.org/x/oauth2"

	"github.com/getfusi/mini/internal/auth/authtest"
	"github.com/getfusi/mini/internal/catalog"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
	"github.com/getfusi/mini/internal/testutil"
)

func startWithNotesAndLinear(t *testing.T) (Setup, *Run) {
	t.Helper()
	setup := Setup{
		ConfigDir: t.TempDir(),
		Add: []catalog.Entry{
			{Name: "linear", URL: "https://linear.example/mcp"},
			{Name: "notes", URL: "https://notes.example/mcp"},
		},
		Probe: newFakeProbe(false).probe,
	}
	configtest.WriteServer(t, setup.ConfigDir, config.ServerConfig{Name: "files", URL: "https://files.example/mcp"})
	run := mustStart(t, setup, Plan{Add: setup.Add})
	run.Save()
	run.session.WaitChecks()
	return setup, run
}

func saveLogin(t *testing.T, configDir, name string) {
	t.Helper()
	sc, err := config.LoadServer(configDir, name)
	if err != nil {
		t.Fatal(err)
	}
	authtest.SaveToken(t, authtest.TokenFile{
		ConfigDir: configDir, ServerName: name, Server: sc, Token: &oauth2.Token{AccessToken: "tok"},
	})
}

func TestRunPrepareLogin(t *testing.T) {
	t.Run("a server mini had logs in to mini, and nothing moves", func(t *testing.T) {
		setup, run := startWithNotesAndLinear(t)

		if got := run.PrepareLogin("files"); got != setup.ConfigDir {
			t.Errorf("files' login goes to %q, want mini's config dir %q", got, setup.ConfigDir)
		}
		if configtest.ServerSaved(t, setup.ConfigDir, "notes") {
			t.Error("notes is in mini after another server's login, want it still staged")
		}
	})

	t.Run("a server the run adds moves into mini, so mini's login can show its tools", func(t *testing.T) {
		setup, run := startWithNotesAndLinear(t)

		if got := run.PrepareLogin("notes"); got != setup.ConfigDir {
			t.Errorf("notes' login goes to %q, want mini's config dir %q", got, setup.ConfigDir)
		}
		if !configtest.ServerSaved(t, setup.ConfigDir, "notes") {
			t.Error("notes isn't in mini after PrepareLogin, want it there for the daemon to log in to")
		}
		if configtest.ServerSaved(t, run.stage.dir, "notes") {
			t.Error("notes is still in the stage, want it only in mini")
		}
		statuses, err := run.ServerStatuses()
		if err != nil {
			t.Fatal(err)
		}
		if got := statusNames(statuses); !slices.Equal(got, []string{"files", "linear", "notes"}) {
			t.Errorf("statuses = %v, want each server once", got)
		}
	})

	t.Run("a server that can't move into mini logs in to the stage", func(t *testing.T) {
		setup, run := startWithNotesAndLinear(t)
		configtest.WriteServer(
			t,
			setup.ConfigDir,
			config.ServerConfig{Name: "notes", URL: "https://theirs.example/mcp"},
		)

		if got := run.PrepareLogin("notes"); got != run.stage.dir {
			t.Errorf("notes' login goes to %q, want the stage: notes was added outside init", got)
		}
		if !configtest.ServerSaved(t, run.stage.dir, "notes") {
			t.Error("notes left the stage, want it kept there")
		}
	})

	t.Run("finishing reports a moved server as added and keeps its file as the page left it", func(t *testing.T) {
		setup, run := startWithNotesAndLinear(t)
		run.PrepareLogin("notes")
		edited := string(testutil.ReadFile(t, config.ServerPath(setup.ConfigDir, "notes"))) +
			"permissions:\n  tools: {delete_note: disabled}\n"
		testutil.WriteFile(t, config.ServerPath(setup.ConfigDir, "notes"), edited)
		run.Save()

		report := run.Finish(context.Background(), ConnectParams{Choice: DontConnect})

		if !slices.Equal(report.Added, []string{"linear", "notes"}) || len(report.WriteErrors) > 0 {
			t.Errorf("Added = %v, write errors %v; want linear and notes added", report.Added, report.WriteErrors)
		}
		got := string(testutil.ReadFile(t, config.ServerPath(setup.ConfigDir, "notes")))
		if !strings.Contains(got, "delete_note") {
			t.Errorf("notes.yaml after Finish =\n%s\nwant the tool disabled on its page kept", got)
		}
	})

	t.Run("quitting keeps a moved server that signed in and removes one that didn't", func(t *testing.T) {
		setup, run := startWithNotesAndLinear(t)
		run.PrepareLogin("notes")
		run.PrepareLogin("linear")
		saveLogin(t, setup.ConfigDir, "notes")

		kept := run.Close()

		if !slices.Equal(kept, []string{"notes"}) {
			t.Errorf("kept = %v, want [notes], the one server signed in to", kept)
		}
		if !configtest.ServerSaved(t, setup.ConfigDir, "notes") {
			t.Error("notes isn't in mini after quitting, want its login kept")
		}
		if configtest.ServerSaved(t, setup.ConfigDir, "linear") {
			t.Error("linear is in mini after quitting, want a server whose login didn't finish removed")
		}
		assertNoStage(t, run)
	})

	t.Run("unticking a moved server removes it from mini", func(t *testing.T) {
		setup, run := startWithNotesAndLinear(t)
		run.PrepareLogin("notes")
		saveLogin(t, setup.ConfigDir, "notes")
		run.Plan.Add = setup.Add[:1]

		removed := run.Save()

		if !slices.Equal(removed, []string{"notes"}) || configtest.ServerSaved(t, setup.ConfigDir, "notes") {
			t.Errorf("removed %v, notes in mini %v; want notes removed from mini",
				removed, configtest.ServerSaved(t, setup.ConfigDir, "notes"))
		}
	})
}

func statusNames(statuses []ServerStatus) []string {
	var names []string
	for _, s := range statuses {
		names = append(names, s.Name)
	}
	return names
}
