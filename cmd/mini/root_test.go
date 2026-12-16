//go:build test

package main

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/oauth2"

	"github.com/getfusi/mini/internal/auth"
	"github.com/getfusi/mini/internal/config/configtest"
	"github.com/getfusi/mini/internal/testutil"
)

func TestPersistentConfigPosition(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		name string
		args []string
	}{
		{"before subcommand", []string{"--config", dir, "ls"}},
		{"after subcommand", []string{"ls", "--config", dir}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cmd := newRootCmd()
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetErr(&out)
			cmd.SetArgs(tc.args)
			if err := cmd.Execute(); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out.String(), "no servers yet") {
				t.Fatalf("output %q did not use %s", out.String(), filepath.Clean(dir))
			}
		})
	}
}

func TestMissingDefaultConfigRequiresExplicitDirectory(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("HOME", "")
	t.Setenv("USERPROFILE", "")

	run := func(args ...string) error {
		t.Helper()
		cmd := newRootCmd()
		cmd.SetOut(new(bytes.Buffer))
		cmd.SetErr(new(bytes.Buffer))
		cmd.SetArgs(args)
		return cmd.Execute()
	}
	err := run("ls")
	testutil.ErrorContains(t, err, "cannot determine default config directory; pass --config DIR")
	if _, statErr := os.Stat(filepath.Join(dir, ".mini")); !os.IsNotExist(statErr) {
		t.Fatalf("working-directory .mini stat error = %v, want no directory created", statErr)
	}
	if commandErr := run("--config", filepath.Join(dir, "selected"), "ls"); commandErr != nil {
		t.Fatalf("ls with explicit --config: %v", commandErr)
	}
	for _, args := range [][]string{{"help"}, {"--help"}, {"version"}, {"--version"}} {
		if commandErr := run(args...); commandErr != nil {
			t.Errorf("%v: %v", args, commandErr)
		}
	}
	err = run("--config", dir, "call", "server", "tool", "--json", "--raw")
	testutil.ErrorContains(t, err, "choose only one output mode")
}

func TestCommandLogsGoToAFileNotTheTerminal(t *testing.T) {
	var terminal bytes.Buffer
	previous := slog.Default()
	terminalLogger := slog.New(slog.NewTextHandler(&terminal, nil))
	slog.SetDefault(terminalLogger)
	t.Cleanup(func() { slog.SetDefault(previous) })
	configDir := t.TempDir()
	failed := errors.New("server unhealthy")
	root := &cobra.Command{Use: "mini", SilenceErrors: true, SilenceUsage: true}
	parent := &cobra.Command{Use: "daemon"}
	parent.AddCommand(&cobra.Command{Use: "status", RunE: func(*cobra.Command, []string) error {
		slog.Warn("upstream http request retrying")
		return failed
	}})
	root.AddCommand(parent)
	logToFileWhileRunning(root, &rootOptions{configDir: configDir})
	root.SetArgs([]string{"daemon", "status"})

	if err := root.Execute(); !errors.Is(err, failed) {
		t.Fatalf("err = %v, want the command's own error", err)
	}

	if terminal.Len() != 0 {
		t.Errorf("terminal got %q, want no log lines", terminal.String())
	}
	logged := testutil.ReadFile(t, filepath.Join(configDir, "internal", "cli.log"))
	if !strings.Contains(string(logged), "upstream http request retrying") {
		t.Errorf("cli.log = %q, want the warning", logged)
	}
	if slog.Default() != terminalLogger {
		t.Error("logging was not handed back after the failed command")
	}
}

func TestAuthIsNotACommand(t *testing.T) {
	cmd := newRootCmd()
	cmd.SetOut(new(bytes.Buffer))
	cmd.SetErr(new(bytes.Buffer))
	cmd.SetArgs([]string{"--config", t.TempDir(), "auth", "linear"})
	err := cmd.Execute()
	testutil.ErrorContains(t, err, `unknown command "auth"`)
	if got := exitCodeFor(err); got != 2 {
		t.Errorf("exit code = %d, want 2 (usage)", got)
	}
}

type toolListingCommand struct {
	name string
	run  func(configDir string) error
}

func toolListingCommands() []toolListingCommand {
	return []toolListingCommand{
		{"ls SERVER", func(dir string) error { return runList(dir, []string{"live"}, io.Discard) }},
		{"status without a daemon", func(dir string) error { return runStatus(dir, io.Discard) }},
		{"test", func(dir string) error { return runTest(dir, 5*time.Second, io.Discard) }},
	}
}

func TestToolListingCommands_sendTheServersOwnHeaderOverASavedLogin(t *testing.T) {
	for _, cmd := range toolListingCommands() {
		t.Run(cmd.name, func(t *testing.T) {
			expired := &oauth2.Token{
				AccessToken:  "stored-access",
				RefreshToken: "r1",
				Expiry:       time.Now().Add(-time.Hour),
			}
			s := writeOAuthServerWithLogin(t, expired)
			s.server.Headers = map[string]string{"Authorization": "Bearer pat-123"}
			configtest.WriteServer(t, s.configDir, s.server)

			if err := cmd.run(s.configDir); err != nil {
				t.Fatalf("%s: %v", cmd.name, err)
			}

			if got := s.upstream.srv.Last("tools/list").Header.Get("Authorization"); got != "Bearer pat-123" {
				t.Errorf("tools/list Authorization = %q, want the hand-set Bearer pat-123", got)
			}
			if hits := s.token.Hits.Load(); hits != 0 {
				t.Errorf("token endpoint hits = %d, want 0: the saved login isn't used", hits)
			}
		})
	}
}

func TestToolListingCommands_renewALoginTheServerTurnsAway(t *testing.T) {
	for _, cmd := range toolListingCommands() {
		t.Run(cmd.name, func(t *testing.T) {
			valid := &oauth2.Token{AccessToken: "stored-access", RefreshToken: "r1", Expiry: time.Now().Add(time.Hour)}
			s := writeOAuthServerWithLogin(t, valid)
			s.upstream.revokedAccessToken.Store("stored-access")

			if err := cmd.run(s.configDir); err != nil {
				t.Fatalf("%s: %v", cmd.name, err)
			}

			if hits := s.token.Hits.Load(); hits != 1 {
				t.Errorf("token endpoint hits = %d, want 1", hits)
			}
			if got := s.upstream.srv.Last("tools/list").Header.Get("Authorization"); got != "Bearer refreshed" {
				t.Errorf("tools/list Authorization = %q, want Bearer refreshed", got)
			}
			login, err := auth.LoadLogin(s.configDir, "live")
			if err != nil {
				t.Fatalf("LoadLogin: %v", err)
			}
			if login.Token.AccessToken != "refreshed" {
				t.Errorf("saved access token = %q, want refreshed", login.Token.AccessToken)
			}
		})
	}
}
