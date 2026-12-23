//go:build test

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/daemon"
	"github.com/getfusi/mini/internal/testutil"
	"github.com/getfusi/mini/internal/transport"
)

type startRecorder struct {
	upstream *upstreamServer
	folders  []string
	started  []*transport.FakeConnection
	startErr error
}

func newStartRecorder(sc config.ServerConfig) *startRecorder {
	r := &startRecorder{upstream: &upstreamServer{
		cfg: sc, clock: clock.NewFake(), conn: answeringConn(), ready: true, mainFolder: folderForMainProcess(),
	}}
	r.upstream.open = func(_ context.Context, _ config.ServerConfig, dir string) (
		transport.Connection, transport.ToolList, error,
	) {
		r.folders = append(r.folders, dir)
		if r.startErr != nil {
			return nil, transport.ToolList{}, r.startErr
		}
		conn := answeringConn()
		r.started = append(r.started, conn)
		return conn, transport.ToolList{}, nil
	}
	return r
}

func answeringConn() *transport.FakeConnection {
	return &transport.FakeConnection{Responses: map[string]json.RawMessage{"tools/call": pingOKResult}}
}

func chatIn(srv *Server, id, folder string) *Session {
	chat := srv.sessions.getOrCreate(id)
	chat.setServerFolder(url.PathEscape(folder))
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
			if !tc.starts {
				if len(server.folders) != 0 {
					t.Errorf("started in %q, want no process besides the main one", server.folders)
				}
				return
			}
			if len(server.folders) != 1 || !serverFolderAt(server.folders[0]).same(serverFolderAt(project)) {
				t.Errorf("started in %q, want one process in the chat's folder", server.folders)
			}
		})
	}
}

func TestDispatch_aServerThatNeedsNoFolderIsCalledWithoutOpeningTheChatsFolder(t *testing.T) {
	for name, sc := range map[string]config.ServerConfig{
		"URL server":             {Transport: config.TransportHTTP},
		"URL server per session": {Transport: config.TransportHTTP, SessionMode: config.SessionModePerSession},
		"session_mode: shared":   {Command: "svc", SessionMode: config.SessionModeShared},
		"Chrome DevTools":        command("npx", "chrome-devtools-mcp"),
	} {
		t.Run(name, func(t *testing.T) {
			srv, server := newInternalTestServer(t), newStartRecorder(sc)
			chat := chatIn(srv, "chat", folderThatBlocksWhenOpened(t))

			done := testutil.RunInBackground(func() error {
				_, _, err := srv.dispatchRaw(
					context.Background(),
					dispatchParams{Upstream: server.upstream, Tool: "ping", Session: chat},
				)
				return err
			})

			if err := testutil.WaitForReceive(t, done, "the call, which must not open the chat's folder"); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// Opening a FIFO waits for a writer, as opening Documents on macOS waits for the user to allow it.
func folderThatBlocksWhenOpened(t *testing.T) string {
	t.Helper()
	fifo := filepath.Join(t.TempDir(), "folder")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if writer, err := os.OpenFile(fifo, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			writer.Close()
		}
	})
	return fifo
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

	server.call(t, srv, chatIn(srv, "first", project))
	server.call(t, srv, chatIn(srv, "second", link))
	server.call(t, srv, chatIn(srv, "elsewhere", t.TempDir()))

	if len(server.started) != 2 {
		t.Errorf(
			"started in %q, want one process for the project and one for the other folder",
			server.folders,
		)
	}
}

func TestDispatch_aDeletedFolderKeepsItsProcessUntilTheFolderIsMadeAgain(t *testing.T) {
	for name, throughLink := range map[string]bool{"direct path": false, "path through a symlink": true} {
		t.Run(name, func(t *testing.T) { checkFolderDeletedAndMadeAgain(t, throughLink) })
	}
}

func checkFolderDeletedAndMadeAgain(t *testing.T, throughLink bool) {
	t.Helper()
	srv, fc := newEvictionTestServer(t, &bytes.Buffer{})
	pass := startEvictionLoop(t, srv, fc)
	server := newStartRecorder(command("svc"))
	project := makeFolder(t, filepath.Join(t.TempDir(), "worktree"))
	chatFolder := project
	if throughLink {
		chatFolder = filepath.Join(t.TempDir(), "link")
		if err := os.Symlink(project, chatFolder); err != nil {
			t.Fatal(err)
		}
	}
	chatIn(srv, "chat", chatFolder).openToolsChangedStream()
	callFromChat := func() { server.call(t, srv, chatIn(srv, "chat", chatFolder)) }

	callFromChat()
	// Moved, not deleted: a new folder could otherwise get the deleted one's file number.
	moveFolder(t, project, project+"-old")
	callFromChat()
	pass(7 * time.Minute)
	if len(server.started) != 1 || server.started[0].Closed {
		t.Fatalf(
			"once the folder was gone: started in %q, first closed = %v; want the open chat to keep its first process",
			server.folders,
			server.started[0].Closed,
		)
	}

	makeFolder(t, project)
	callFromChat()
	if len(server.started) != 2 || server.started[0].Closed {
		t.Fatalf(
			"once the folder was made again: started in %q, first closed = %v; want a second process, the first left open",
			server.folders,
			server.started[0].Closed,
		)
	}
	pass(7 * time.Minute)
	if !server.started[0].Closed || server.started[1].Closed {
		t.Errorf("closed = %v and %v, want only the old folder's process closed",
			server.started[0].Closed, server.started[1].Closed)
	}
}

func makeFolder(t *testing.T, path string) string {
	t.Helper()
	if err := os.Mkdir(path, 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func moveFolder(t *testing.T, from, to string) {
	t.Helper()
	if err := os.Rename(from, to); err != nil {
		t.Fatal(err)
	}
}

func TestDispatch_aDeletedFoldersChatIsNotServedFromAnotherFolderWithTheSameFileNumber(t *testing.T) {
	srv, server := newInternalTestServer(t), newStartRecorder(command("svc"))
	deleted := makeFolder(t, filepath.Join(t.TempDir(), "deleted"))
	chatIn(srv, "stranded", deleted)
	other := filepath.Join(t.TempDir(), "other")
	moveFolder(t, deleted, other) // gives other the file number, as Linux can when it reuses one
	server.call(t, srv, chatIn(srv, "elsewhere", other))

	server.call(t, srv, chatIn(srv, "stranded", deleted))

	if len(server.folders) != 2 || filepath.Base(server.folders[1]) != "deleted" {
		t.Errorf("started in %q, want the second start in the deleted folder, where it fails", server.folders)
	}
}

func TestDispatch_aServerThatCannotStartIsTriedOncePerCall(t *testing.T) {
	srv, server := newInternalTestServer(t), newStartRecorder(command("svc"))
	server.startErr = errors.New("exit status 1")
	chat := chatIn(srv, "chat", t.TempDir())

	for call := 1; call <= 2; call++ {
		_, _, err := srv.dispatchRaw(
			t.Context(),
			dispatchParams{Upstream: server.upstream, Tool: "ping", Session: chat},
		)
		if !errors.Is(err, server.startErr) {
			t.Fatalf("call %d error = %v, want the start's error", call, err)
		}
		if len(server.folders) != call {
			t.Fatalf("%d starts after %d calls, want one per call", len(server.folders), call)
		}
	}
}

func TestClose_closesTheServersOfFolders(t *testing.T) {
	srv, server := newInternalTestServer(t), newStartRecorder(command("svc"))
	server.call(t, srv, chatIn(srv, "chat", t.TempDir()))

	srv.Close()

	if !server.started[0].Closed {
		t.Error("the folder's server still runs after mini stopped")
	}
}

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

func TestRunSessionEviction_leavesAFoldersServerOpenDuringALongCall(t *testing.T) {
	srv, fc := newEvictionTestServer(t, &bytes.Buffer{})
	pass := startEvictionLoop(t, srv, fc)
	server := newStartRecorder(command("svc"))
	chat := chatIn(srv, "chat", t.TempDir())
	server.call(t, srv, chat)
	_, endCall := srv.separateConnOwner(server.upstream, chat)

	pass(unusedServerLimit + 2*time.Minute)
	if server.started[0].Closed {
		t.Fatal("the folder's server was closed during a call")
	}
	endCall()
	pass(unusedServerLimit + 2*time.Minute)

	if !server.started[0].Closed {
		t.Error("the folder's server still runs long after its last call")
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
	f := newTerminalFixture(t)
	f.folder = folder
	if w := f.post(t.Context(), daemon.ServerToolsPath); w.Code != 409 || f.u.calls.Load() != 0 {
		t.Fatalf("terminal used forbidden folder: %d", w.Code)
	}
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
	chat.setServerFolder(url.PathEscape(folder))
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
