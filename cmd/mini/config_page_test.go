package main

import (
	"bytes"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/daemon"
	"github.com/getfusi/mini/internal/testutil"
)

const testPageURL = "http://127.0.0.1:4711/#t=secret-entry-token"

func TestRunConfigPage_aNameWithNoFileSaysToRunMiniLsAndStartsNothing(t *testing.T) {
	configDir := t.TempDir()

	err := runConfigPage(configDir, "missing", &bytes.Buffer{})

	if err == nil || !strings.Contains(err.Error(), `"mini ls"`) {
		t.Errorf("runConfigPage = %v, want a message naming mini ls", err)
	}
	if daemon.Running(configDir) {
		t.Error("mini was started for a server that doesn't exist")
	}
}

func TestStartMini_aConfigDirTooLongForASocketSaysToPassAShorterOne(t *testing.T) {
	configDir := filepath.Join(t.TempDir(), strings.Repeat("d", 120))

	_, _, err := startMini(configDir, "svc")

	if err == nil || !strings.Contains(err.Error(), "--config") || strings.Contains(err.Error(), "daemon") {
		t.Errorf("startMini = %v, want the too-long path and the --config fix, without naming the daemon", err)
	}
}

func TestShowConfigPage_opensTheLinkAndPrintsItForWhenNoBrowserOpens(t *testing.T) {
	var opened string
	var out bytes.Buffer

	showConfigPage(showConfigPageParams{
		configDir: defaultConfigDir(t), name: "svc", url: testPageURL, out: &out,
		opener: func(arg string) error { opened = arg; return nil },
	})

	want := "Opened svc's page in your browser. If it didn't open, go to: " + testPageURL + "\n" +
		"The link works once, within 10 minutes. For a new one, run `mini config svc`.\n"
	if opened != testPageURL || out.String() != want {
		t.Errorf("opened %q, printed %q; want the link opened and printed as %q", opened, out.String(), want)
	}
}

func TestShowConfigPage_anotherConfigDirIsNamedInTheCommandForANewLink(t *testing.T) {
	var out bytes.Buffer

	showConfigPage(showConfigPageParams{configDir: "/tmp/team's mini", name: "svc", url: testPageURL, out: &out})

	if want := "run `mini --config '/tmp/team'\\''s mini' config svc`"; !strings.Contains(out.String(), want) {
		t.Errorf("printed %q, want it to say %s", out.String(), want)
	}
}

func defaultConfigDir(t *testing.T) string {
	t.Helper()
	dir, err := config.DefaultConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestShowConfigPage_withNoBrowserOrOneThatFailsPrintsOnlyTheURL(t *testing.T) {
	for name, opener := range map[string]func(string) error{
		"browser turned off": nil,
		"browser fails":      func(string) error { return errors.New("no such browser") },
	} {
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer

			showConfigPage(showConfigPageParams{
				configDir: defaultConfigDir(t), name: "svc", url: testPageURL, out: &out, opener: opener,
			})

			want := "Open svc's page: " + testPageURL + "\n" +
				"The link works once, within 10 minutes. For a new one, run `mini config svc`.\n"
			if out.String() != want {
				t.Errorf("printed %q, want %q, not that the browser opened", out.String(), want)
			}
		})
	}
}

func TestRequestConfigPage_anOlderMiniIsStoppedForThisConfigDirOnly(t *testing.T) {
	socket := filepath.Join(testutil.ShortTempDir(t), "d.sock")
	testutil.StartUnixServer(t, socket, http.NotFound)
	configDir := "/tmp/team's mini"

	_, err := requestConfigPage(configPageRequest{configDir: configDir, socket: socket, token: "t", server: "svc"})

	want := "`mini --config '/tmp/team'\\''s mini' daemon stop`"
	if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "pkill") {
		t.Fatalf("requestConfigPage = %v, want it to name %s", err, want)
	}
	if again := `run "mini --config '/tmp/team'\''s mini' config svc" again`; !strings.Contains(err.Error(), again) {
		t.Errorf("requestConfigPage = %v, want it to say %s", err, again)
	}
}
