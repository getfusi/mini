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

func sameFolder(a, b string) bool {
	infoA, errA := os.Stat(a)
	infoB, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(infoA, infoB)
}

// mainFolder is where a server's main process starts: mini's own folder, or home once that one is deleted, because many
// servers can't start in a deleted folder and without a main process no chat gets their tools.
func mainFolder() string {
	if own, err := os.Getwd(); err == nil && sameFolder(own, ".") {
		return own
	}
	home, _ := os.UserHomeDir() //nolint:errcheck // Without a home, the server starts in mini's own folder.
	return home
}

// connOwner is the chat or folder whose own connection serves the call, or nil for the server's main connection.
func (s *Server) connOwner(sc config.ServerConfig, chat *Session) (owner *Session, release func()) {
	folder := chat.startFolder()
	switch {
	case sc.SessionMode == config.SessionModePerSession:
		return chat, func() {}
	case sc.SessionMode == config.SessionModeShared, sc.IsHTTPTransport(), isChromeDevTools(sc),
		folder == "", sameFolder(folder, "."):
		return nil, func() {}
	}
	return s.acquireFolder(folder)
}

// Chrome DevTools uses one browser profile per computer, so a second copy fails to open its browser.
func isChromeDevTools(sc config.ServerConfig) bool {
	const pkg = "chrome-devtools-mcp"
	return filepath.Base(sc.Command) == pkg || slices.ContainsFunc(sc.Args, func(arg string) bool {
		name, _, _ := strings.Cut(arg, "@")
		return name == pkg
	})
}

func (s *Server) acquireFolder(folder string) (*Session, func()) {
	key := s.folderKey(folder)
	info, _ := os.Stat(key) //nolint:errcheck // a deleted folder keeps its servers until another takes its place
	if known := s.folders.get(key); known != nil && known.isInDeletedFolder(info) {
		s.folders.setAside(key, known)
	}
	owner, release := s.folders.acquire(key)
	owner.mu.Lock()
	owner.folder = key
	if owner.folderInfo == nil {
		owner.folderInfo = info
	}
	owner.mu.Unlock()
	return owner, release
}

// A server started in a folder that was deleted and made again, as git worktrees are, still runs in the deleted one.
func (s *Session) isInDeletedFolder(current os.FileInfo) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.folderInfo != nil && current != nil && !os.SameFile(s.folderInfo, current)
}

// folderKey names a folder the same way however a chat reached it: through a symlink, or in another case on macOS.
func (s *Server) folderKey(folder string) string {
	if resolved, err := filepath.EvalSymlinks(folder); err == nil {
		folder = resolved
	}
	if s.folders.get(folder) != nil {
		return folder
	}
	for _, owner := range s.folders.snapshotSessions() {
		if known := owner.startFolder(); sameFolder(known, folder) {
			return known
		}
	}
	return folder
}

// An open chat keeps its servers running however long it is quiet, so that a browser it opened stays open.
func (s *Server) closeUnusedServers() {
	chats := s.sessions.snapshotSessions()
	for _, chat := range chats {
		if !chat.toolsChanged.hasOpenStream() {
			continue
		}
		chat.touch()
		if owner := s.folders.get(s.folderKey(chat.startFolder())); owner != nil {
			owner.touch()
		}
	}
	deadline := s.clock.Now().Add(-unusedServerLimit)
	inParallel(slices.Values(s.folders.collectIdleSessions(deadline)), func(unused evictedSession) {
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

// Tools come from the main process, so mini never offers one that another process of the server adds.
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
