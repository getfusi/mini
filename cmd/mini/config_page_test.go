package main

import (
	"bytes"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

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
		name: "svc", url: testPageURL, out: &out,
		opener: func(arg string) error { opened = arg; return nil },
	})

	if opened != testPageURL || !strings.Contains(out.String(), "Opened svc's page") ||
		!strings.Contains(out.String(), testPageURL) {
		t.Errorf("opened %q, printed %q; want the link opened and printed", opened, out.String())
	}
}

func TestShowConfigPage_withNoBrowserOrOneThatFailsPrintsOnlyTheURL(t *testing.T) {
	for name, opener := range map[string]func(string) error{
		"browser turned off": nil,
		"browser fails":      func(string) error { return errors.New("no such browser") },
	} {
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer

			showConfigPage(showConfigPageParams{
				name: "svc", url: testPageURL, out: &out, opener: opener,
			})

			if out.String() != "Open svc's page: "+testPageURL+"\n" {
				t.Errorf("printed %q, want only the URL, not that the browser opened", out.String())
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
		t.Errorf("requestConfigPage = %v, want it to name %s", err, want)
	}
}
