package main

import (
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
)

type logFile struct {
	path  string
	level slog.Level
	mu    sync.Mutex
	file  *os.File
	err   error
}

// newLogFile keeps what is logged at level or above; lines from the log package count as that level.
func newLogFile(configDir, name string, level slog.Level) *logFile {
	return &logFile{path: filepath.Join(configDir, "internal", name), level: level}
}

func (l *logFile) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file == nil && l.err == nil {
		l.file, l.err = openLogFile(l.path)
	}
	if l.err != nil {
		// Nowhere to put it: dropping it beats mixing it into command output.
		return len(p), nil
	}
	return l.file.Write(p)
}

func openLogFile(path string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	return os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
}

func (l *logFile) redirect() (restore func()) {
	previousLogger, previousOutput, previousFlags := slog.Default(), log.Writer(), log.Flags()
	slog.SetDefault(textLogger(l, l.level))
	previousBridgeLevel := slog.SetLogLoggerLevel(l.level)
	return func() {
		slog.SetLogLoggerLevel(previousBridgeLevel)
		slog.SetDefault(previousLogger)
		log.SetOutput(previousOutput)
		log.SetFlags(previousFlags)
		l.close()
	}
}

func (l *logFile) close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file != nil {
		l.file.Close() //nolint:errcheck // every write already went through
	}
}

func (l *logFile) written() (string, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.path, l.file != nil
}
