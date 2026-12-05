package main

import (
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/testutil"
)

func TestLogFile(t *testing.T) {
	t.Run("a run that logs nothing leaves no file", func(t *testing.T) {
		configDir := t.TempDir()
		logs := newLogFile(configDir, "test.log", slog.LevelInfo)
		logs.redirect()()
		if path, ok := logs.written(); ok {
			t.Errorf("written = %s, want nothing", path)
		}
		if _, err := os.Stat(filepath.Join(configDir, "internal")); !os.IsNotExist(err) {
			t.Errorf("internal dir: %v, want it never created", err)
		}
	})
	t.Run("what is logged lands in the file, and the log goes back afterward", func(t *testing.T) {
		before, beforeFlags := log.Writer(), log.Flags()
		logs := newLogFile(t.TempDir(), "test.log", slog.LevelInfo)
		restore := logs.redirect()
		log.Print("probe failed")
		restore()
		path, ok := logs.written()
		if !ok {
			t.Fatal("written = false after a log line")
		}
		if data := testutil.ReadFile(t, path); !strings.Contains(string(data), "probe failed") {
			t.Errorf("log file = %q, want the logged line", data)
		}
		if log.Writer() != before || log.Flags() != beforeFlags {
			t.Error("the log still writes to the file, or with other flags, after restore")
		}
	})
	t.Run("a warnings file skips routine messages and keeps warnings and the log package's lines", func(t *testing.T) {
		logs := newLogFile(t.TempDir(), "test.log", slog.LevelWarn)
		restore := logs.redirect()
		slog.Info("upstream supports MCP 2026-07-28", "server", "github")
		if path, ok := logs.written(); ok {
			t.Fatalf("written = %s after an info message, want nothing, so init points to no file", path)
		}
		slog.Warn("could not persist authorization challenge")
		log.Print("login to svc failed")
		restore()
		path, ok := logs.written()
		if !ok {
			t.Fatal("written = false after a warning")
		}
		data := string(testutil.ReadFile(t, path))
		for _, want := range []string{"could not persist authorization challenge", `level=WARN msg="login to svc failed"`} {
			if !strings.Contains(data, want) {
				t.Errorf("log file = %q, want %q", data, want)
			}
		}
	})
	t.Run("restore puts back the level the log package's lines are logged at", func(t *testing.T) {
		logs := newLogFile(t.TempDir(), "test.log", slog.LevelWarn)
		logs.redirect()()
		if level := slog.SetLogLoggerLevel(slog.LevelInfo); level != slog.LevelInfo {
			t.Errorf("log package level after restore = %v, want INFO", level)
		}
	})
}
