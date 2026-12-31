package server

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/transport"
)

const (
	unusedServerLimit         = 5 * time.Minute
	unusedServerCheckInterval = time.Minute
)

type serverFolder struct {
	path     string
	identity os.FileInfo // nil if the folder was never seen to exist
	deleted  bool
}

func serverFolderAt(path string) serverFolder {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	identity, _ := os.Stat(path) //nolint:errcheck // Starting a server there reports a missing folder.
	return serverFolder{path: path, identity: identity}
}

func (f serverFolder) same(other serverFolder) bool {
	if f.identity == nil || other.identity == nil {
		return f.path == other.path
	}
	// Linux can give a deleted folder's file number to the next new folder.
	reused := (f.deleted || other.deleted) && f.path != other.path
	return !reused && os.SameFile(f.identity, other.identity)
}

func folderForMainProcess(sc config.ServerConfig) serverFolder {
	home, _ := os.UserHomeDir() //nolint:errcheck // Without a home, the server starts in mini's own folder.
	// One project's files, such as node_modules, mustn't decide what the copy that serves every project runs.
	if home != "" && isSharedByEveryFolder(sc) {
		return serverFolderAt(home)
	}
	if path, err := os.Getwd(); err == nil {
		if own := serverFolderAt(path); own.same(serverFolderAt(".")) {
			return own
		}
	}
	// Many servers can't start in a deleted folder, and without a main process no chat gets their tools.
	return serverFolderAt(home)
}

func isSharedByEveryFolder(sc config.ServerConfig) bool {
	return sc.SessionMode != config.SessionModePerSession && !runsPerFolder(sc)
}

func (s *Server) separateConnOwner(u *upstreamServer, chat *Session) (owner *Session, release func()) {
	if u.cfg.SessionMode == config.SessionModePerSession {
		return chat, func() {}
	}
	if !runsPerFolder(u.cfg) {
		return nil, func() {}
	}
	folder := chat.allowedServerFolder()
	if folder.path == "" || folder.same(u.mainProcessFolder()) {
		return nil, func() {}
	}
	return s.sessionsByFolder.acquireForFolder(folder)
}

func runsPerFolder(sc config.ServerConfig) bool {
	return sc.SessionMode != config.SessionModePerSession && sc.SessionMode != config.SessionModeShared &&
		!sc.IsHTTPTransport() && !allowsOneCopyPerComputer(sc)
}

// Chrome DevTools uses one browser profile per computer, so a second copy fails to open its browser.
func allowsOneCopyPerComputer(sc config.ServerConfig) bool {
	const pkg = "chrome-devtools-mcp"
	return filepath.Base(sc.Command) == pkg || slices.ContainsFunc(sc.Args, func(arg string) bool {
		name, _, _ := strings.Cut(arg, "@")
		return name == pkg
	})
}

func (s *Server) closeUnusedServers() {
	chats := s.sessions.snapshotSessions()
	for _, chat := range chats {
		if !chat.toolsChanged.hasOpenStream() {
			continue
		}
		// A quiet chat may still need the browser it opened.
		chat.touch()
		if owner := s.sessionsByFolder.getForFolder(chat.lastServerFolder()); owner != nil {
			owner.touch()
		}
	}
	deadline := s.clock.Now().Add(-unusedServerLimit)
	inParallel(slices.Values(s.sessionsByFolder.collectIdleSessions(deadline)), func(unused evictedSession) {
		s.logger.Info("closing the servers of a folder with no open chat")
		unused.session.Close()
	})
	var unused []transport.Connection
	for _, chat := range chats {
		unused = append(unused, chat.takeUnusedServers(deadline)...)
	}
	inParallel(slices.Values(unused), func(conn transport.Connection) {
		conn.Close() //nolint:errcheck // The chat is gone; nobody is left to act on the error.
	})
}

func (s *Session) takeUnusedServers(deadline time.Time) []transport.Connection {
	if s.toolsChanged.hasOpenStream() {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.activeCalls != 0 || !s.lastUsed.Before(deadline) {
		return nil
	}
	var unused []transport.Connection
	for upstream, conn := range s.conns {
		if !upstream.cfg.IsHTTPTransport() {
			unused = append(unused, conn)
			delete(s.conns, upstream)
		}
	}
	return unused
}

func (s *Server) logAddedTools(server string, conn transport.Connection) {
	notifier, ok := conn.(transport.NotificationSource)
	if !ok {
		return
	}
	var once sync.Once
	notifier.SetNotificationHandler(func(n transport.Notification) {
		if n.Method == transport.NotificationToolsChanged {
			once.Do(func() {
				s.logger.Warn("server changed its tools for one folder or chat, so mini doesn't offer the change; "+
					"session_mode: shared would", "server", server)
			})
		}
	})
}
