//go:build test

package main

import (
	"net/http"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/configui"
	"github.com/getfusi/mini/internal/daemon"
	"github.com/getfusi/mini/internal/testutil"
)

func TestDaemonServerStatus_saysWhatTheRunningMiniNeeds(t *testing.T) {
	const file = "/home/u/.mini/servers/svc.yaml"
	cases := []struct {
		name       string
		url        string
		view       configui.ServerView
		want       []string
		wantFailed bool
	}{
		{name: "ready", view: configui.ServerView{State: configui.StateReady, ToolCount: 4}, want: []string{"ok"}},
		{
			name: "command not on mini's PATH",
			view: configui.ServerView{
				State:          configui.StateConnecting,
				Retrying:       true,
				Command:        "npx",
				CommandProblem: configui.CommandNotOnPath,
				ConfigFile:     file,
			},
			want:       []string{"`npx`", "PATH", "mini daemon restart", file},
			wantFailed: true,
		},
		{
			name: "variable mini started without",
			view: configui.ServerView{
				State:      configui.StateFailed,
				MissingEnv: []string{"LINEAR_KEY"},
				ConfigFile: file,
			},
			want:       []string{"LINEAR_KEY", "mini daemon restart", file},
			wantFailed: true,
		},
		{
			name: "variable the shell profile couldn't supply",
			view: configui.ServerView{
				State:             configui.StateFailed,
				MissingEnv:        []string{"LINEAR_KEY"},
				ShellProfileError: "/bin/zsh exited with status 1",
				ConfigFile:        file,
			},
			want: []string{
				"LINEAR_KEY", "mini daemon restart", file,
				"mini couldn't read your shell profile (/bin/zsh exited with status 1)",
			},
			wantFailed: true,
		},
		{
			name:       "needs a login, first or again",
			view:       configui.ServerView{State: configui.StateNeedsLogin},
			want:       []string{"needs a login; run `mini login svc`"},
			wantFailed: true,
		},
		{
			name:       "needs a token, since GitHub doesn't let mini log in by itself",
			url:        "https://api.githubcopilot.com/mcp/",
			view:       configui.ServerView{State: configui.StateNeedsLogin, ConfigFile: file},
			want:       []string{"svc needs a token; add it to " + file},
			wantFailed: true,
		},
		{
			name: "last connect error",
			view: configui.ServerView{
				State:     configui.StateConnecting,
				Retrying:  true,
				LastError: "502 Bad Gateway",
			},
			want:       []string{"502 Bad Gateway"},
			wantFailed: true,
		},
		{
			name: "still starting",
			view: configui.ServerView{State: configui.StateConnecting},
			want: []string{"connecting"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.view.Name = "svc"
			row := daemonStatusRow(
				config.ServerConfig{Name: "svc", URL: tc.url},
				configui.StatusReport{Servers: []configui.ServerView{tc.view}},
			)
			for _, want := range tc.want {
				if !strings.Contains(row.status, want) {
					t.Errorf("status = %q, want it to mention %s", row.status, want)
				}
			}
			if row.failed != tc.wantFailed {
				t.Errorf("failed = %v, want %v", row.failed, tc.wantFailed)
			}
		})
	}
}

func TestStatusViewNote_saysAnOlderRunningMiniCanBeRestarted(t *testing.T) {
	dir := testutil.ShortTempDir(t)
	if _, err := daemon.WriteToken(dir); err != nil {
		t.Fatal(err)
	}
	testutil.StartUnixServer(t, daemon.SocketPath(dir), func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(`{"ok":true,"sessions":1}`)) //nolint:errcheck
	})

	_, err := fetchDaemonStatus(dir)

	if note := terminalNoteFor(
		err,
	); !strings.Contains(note, "older") ||
		!strings.Contains(note, "mini daemon restart") {
		t.Errorf("note for a mini without /status = %q, want it called older with the restart command", note)
	}
	if note := terminalNoteFor(daemon.ErrNotRunning); note != terminalViewNote {
		t.Errorf("note with no mini running = %q, want %q", note, terminalViewNote)
	}
}
