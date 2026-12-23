//go:build test

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/testutil"
	"github.com/getfusi/mini/internal/transport"
)

// startRecorder stands in for a server's processes: main serves shared calls, and each later start is recorded.
type startRecorder struct {
	upstream *upstreamServer
	folders  []string
	started  []*transport.FakeConnection
}

func newStartRecorder(sc config.ServerConfig) *startRecorder {
	r := &startRecorder{upstream: &upstreamServer{cfg: sc, clock: clock.NewFake(), conn: answeringConn()}}
	r.upstream.open = func(_ context.Context, _ config.ServerConfig, dir string) (
		transport.Connection, transport.ToolList, error,
	) {
		conn := answeringConn()
		r.folders, r.started = append(r.folders, dir), append(r.started, conn)
		return conn, transport.ToolList{}, nil
	}
	return r
}

func answeringConn() *transport.FakeConnection {
	return &transport.FakeConnection{Responses: map[string]json.RawMessage{"tools/call": pingOKResult}}
}

func chatIn(srv *Server, id, folder string) *Session {
	chat := srv.sessions.getOrCreate(id)
	chat.setFolder(url.PathEscape(folder))
	return chat
}

func (r *startRecorder) call(t *testing.T, srv *Server, chat *Session) {
	t.Helper()
	if _, _, err := srv.dispatchRaw(
		t.Context(),
		dispatchParams{Upstream: r.upstream, Tool: "ping", Session: chat},
	); err != nil {
		t.Fatal(err)
	}
}

func TestDispatch_startsAProcessInTheChatsFolderOnlyForAServerThatRunsPerFolder(t *testing.T) {
	project := t.TempDir()
	own, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		sc     config.ServerConfig
		folder string
		starts bool
	}{
		"command server":                {sc: config.ServerConfig{Command: "svc"}, folder: project, starts: true},
		"chat in mini's own folder":     {sc: config.ServerConfig{Command: "svc"}, folder: own},
		"chat with no known folder":     {sc: config.ServerConfig{Command: "svc"}},
		"session_mode: shared":          {sc: config.ServerConfig{Command: "svc", SessionMode: "shared"}, folder: project},
		"URL server":                    {sc: config.ServerConfig{Transport: config.TransportHTTP}, folder: project},
		"Chrome DevTools through npx":   {sc: command("npx", "-y", "chrome-devtools-mcp@latest"), folder: project},
		"Chrome DevTools installed":     {sc: command("/usr/local/bin/chrome-devtools-mcp"), folder: project},
		"only mentions Chrome DevTools": {sc: command("svc", "--like=chrome-devtools-mcp"), folder: project, starts: true},
	} {
		t.Run(name, func(t *testing.T) {
			srv, server := newInternalTestServer(t), newStartRecorder(tc.sc)
			server.call(t, srv, chatIn(srv, "chat", tc.folder))
			if started := len(server.folders) == 1 && sameFolder(server.folders[0], project); started != tc.starts {
				t.Errorf("started in %q, want its own process in the chat's folder: %v", server.folders, tc.starts)
			}
		})
	}
}

func command(name string, args ...string) config.ServerConfig {
	return config.ServerConfig{Command: name, Args: args}
}

func TestDispatch_chatsWhoseFoldersAreTheSameShareAProcess(t *testing.T) {
	project := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(project, link); err != nil {
		t.Skip("needs symlinks:", err)
	}
	srv, server := newInternalTestServer(t), newStartRecorder(command("svc"))

	if srv.folderKey(link) != srv.folderKey(project) {
		t.Error("a chat's first call through a link must not depend on another chat having named the folder")
	}
	server.call(t, srv, chatIn(srv, "first", project))
	server.call(t, srv, chatIn(srv, "second", link))
	server.call(t, srv, chatIn(srv, "elsewhere", t.TempDir()))

	if len(server.started) != 2 {
		t.Errorf("started in %q, want one process for the project and one for the other folder", server.folders)
	}
}

func TestDispatch_aFolderMadeAgainGetsANewProcessAndTheOldOneCloses(t *testing.T) {
	var logs bytes.Buffer
	srv, fc := newEvictionTestServer(t, &logs)
	pass := startEvictionLoop(t, srv, fc)
	server := newStartRecorder(command("svc"))
	project := filepath.Join(t.TempDir(), "worktree")
	if err := os.Mkdir(project, 0o755); err != nil {
		t.Fatal(err)
	}
	before, after := chatIn(srv, "before", project), chatIn(srv, "after", project)
	after.openToolsChangedStream()
	server.call(t, srv, before)
	// Moved, not deleted: a new folder could otherwise get the deleted one's file number.
	if err := os.Rename(project, project+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(project, 0o755); err != nil {
		t.Fatal(err)
	}

	server.call(t, srv, after)
	server.call(t, srv, before)
	pass(7 * time.Minute)

	if len(server.started) != 2 {
		t.Fatalf("started %d processes, want one for each of the two folders", len(server.started))
	}
	if !server.started[0].Closed || server.started[1].Closed {
		t.Errorf("closed = %v and %v, want only the old folder's process closed",
			server.started[0].Closed, server.started[1].Closed)
	}
}

// startEvictionLoop returns a function that lets time pass, one server check at a time.
func startEvictionLoop(t *testing.T, srv *Server, fc *clock.Fake) (pass func(time.Duration)) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	checked := make(chan struct{})
	stopped := testutil.RunInBackground(func() error {
		srv.runSessionEviction(ctx, 30*time.Minute, func() { checked <- struct{}{} })
		return nil
	})
	t.Cleanup(func() { cancel(); <-stopped })
	if err := fc.BlockUntilContext(t.Context(), 2); err != nil { // the response store's ticker, then the loop's
		t.Fatal(err)
	}
	return func(d time.Duration) {
		t.Helper()
		for ; d > 0; d -= unusedServerCheckInterval {
			fc.Advance(unusedServerCheckInterval)
			testutil.WaitForReceive(t, checked, "the check for unused servers")
		}
	}
}

func newEvictionTestServer(t *testing.T, logs *bytes.Buffer) (*Server, *clock.Fake) {
	t.Helper()
	fc := clock.NewFake()
	cfg := config.DefaultConfig()
	cfg.ResponseDir = t.TempDir()
	srv := New(Params{
		Config: cfg, ConfigDir: t.TempDir(), Clock: fc, Logger: slog.New(slog.NewTextHandler(logs, nil)),
	})
	t.Cleanup(srv.Close)
	return srv, fc
}

func TestRunSessionEviction_closesAServerFiveMinutesAfterItsLastChatLeft(t *testing.T) {
	for name, mode := range map[string]config.SessionMode{"per folder": "", "per chat": config.SessionModePerSession} {
		t.Run(name, func(t *testing.T) {
			var logs bytes.Buffer
			srv, fc := newEvictionTestServer(t, &logs)
			pass := startEvictionLoop(t, srv, fc)
			server := newStartRecorder(config.ServerConfig{Command: "svc", SessionMode: mode})
			project := t.TempDir()
			chat := chatIn(srv, "chat", project)
			stream, _ := chat.openToolsChangedStream()
			server.call(t, srv, chat)

			pass(2 * time.Hour)
			if server.started[0].Closed {
				t.Fatal("the server of an open, quiet chat was closed")
			}
			chat.closeToolsChangedStream(stream)
			pass(4 * time.Minute)
			if server.started[0].Closed {
				t.Fatal("the server was closed within 5 minutes")
			}
			pass(3 * time.Minute)
			if !server.started[0].Closed {
				t.Fatal("the server still runs after its last chat left")
			}
			if strings.Contains(logs.String(), filepath.Base(project)) || strings.Contains(logs.String(), project[:8]) {
				t.Errorf("the log shows the folder: %s", logs.String())
			}
		})
	}
}

func TestTakeUnusedServers_leavesACallInProgressAndURLServersAlone(t *testing.T) {
	store := newSessionStore(clock.NewFake())
	chat, endCall := store.acquire("chat")
	commandServer, urlServer := upstreamNamed("command"), upstreamNamed("url")
	urlServer.cfg.Transport = config.TransportHTTP
	chat.SetConn(commandServer, answeringConn())
	chat.SetConn(urlServer, answeringConn())
	later := chat.clock.Now().Add(time.Hour)

	if taken := chat.takeUnusedServers(later); len(taken) != 0 {
		t.Fatalf("took %d servers during a call, want none", len(taken))
	}
	endCall()

	if taken := chat.takeUnusedServers(later); len(taken) != 1 || chat.Conn(commandServer) != nil {
		t.Errorf("took %d servers, want the command server", len(taken))
	}
	if chat.Conn(urlServer) == nil {
		t.Error("the URL server's connection was taken")
	}
}

func TestDispatch_aFolderProcessThatChangesItsToolsLogsTheSettingOnce(t *testing.T) {
	var logs bytes.Buffer
	srv, _ := newEvictionTestServer(t, &logs)
	server := newStartRecorder(command("svc"))
	server.call(t, srv, chatIn(srv, "chat", t.TempDir()))

	for range 2 {
		server.started[0].EmitNotification(transport.Notification{Method: transport.NotificationToolsChanged})
	}

	if got := strings.Count(logs.String(), "session_mode: shared"); got != 1 {
		t.Errorf("the log names the setting %d times, want once: %s", got, logs.String())
	}
}

func TestDispatch_permissionDeniedFolderUsesNoFolder(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can open chmod 000 folders")
	}
	folder := t.TempDir()
	if err := os.Chmod(folder, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(folder, 0o700) })
	for _, mode := range []config.SessionMode{"", config.SessionModePerSession} {
		t.Run(string(mode), func(t *testing.T) { checkDeniedFolder(t, folder, mode) })
	}
}

func checkDeniedFolder(t *testing.T, folder string, mode config.SessionMode) {
	t.Helper()
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	srv := newInternalTestServer(t)
	server := newStartRecorder(config.ServerConfig{Command: "svc", SessionMode: mode})
	chat := chatIn(srv, "chat", folder)
	server.call(t, srv, chat)
	chat.setFolder(url.PathEscape(folder))
	server.call(t, srv, chat)
	want := 0
	if mode == config.SessionModePerSession {
		want = 1
	}
	if len(server.folders) != want || (want == 1 && server.folders[0] != "") {
		t.Errorf("started in %q, want %d starts with no folder", server.folders, want)
	}
	if strings.Count(logs.String(), "level=WARN") != 1 || strings.Contains(logs.String(), folder) {
		t.Error("want one warning without the folder path")
	}
}
