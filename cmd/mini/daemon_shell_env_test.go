//go:build !windows

package main

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
	"github.com/getfusi/mini/internal/testutil"
)

func recordingShell(t *testing.T) (ranFile string) {
	t.Helper()
	dir := t.TempDir()
	ranFile = filepath.Join(dir, "ran")
	shell := filepath.Join(dir, "shell")
	testutil.WriteFile(t, shell, "#!/bin/sh\ntouch "+ranFile+"\nexport MINI_TEST_PROFILE_SET=synthetic\neval \"$4\"\n")
	if err := os.Chmod(shell, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SHELL", shell)
	t.Cleanup(func() { config.UseShellEnv(config.ShellEnv{}) })
	return ranFile
}

func fillFromRecordingShell(t *testing.T, header string) (ran bool, log string) {
	t.Helper()
	ranFile := recordingShell(t)
	dir := t.TempDir()
	configtest.WriteServer(t, dir, config.ServerConfig{
		Name: "svc", URL: "https://example.com/mcp", Headers: map[string]string{"X-Key": header},
	})
	servers, err := config.LoadServers(dir)
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	_, err = fillEnvFromShellProfile(context.Background(), shellEnvParams{
		ConfigDir: dir, Servers: servers, Logger: slog.New(slog.NewTextHandler(&logs, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	_, statErr := os.Stat(ranFile)
	return statErr == nil, logs.String()
}

func TestFillEnvFromShellProfile_NothingMissing_RunsNoShell(t *testing.T) {
	t.Setenv("MINI_TEST_ALREADY_SET", "set")
	if ran, _ := fillFromRecordingShell(t, "${MINI_TEST_ALREADY_SET}"); ran {
		t.Fatal("the login shell ran, though every variable the servers use was set")
	}
}

func TestFillEnvFromShellProfile_SomethingMissing_LogsOnlyTheNamesFound(t *testing.T) {
	ran, log := fillFromRecordingShell(t, "${MINI_TEST_PROFILE_SET} ${MINI_TEST_PROFILE_UNSET}")
	if !ran {
		t.Fatal("the login shell didn't run, though a variable the servers use was missing")
	}
	if !strings.Contains(log, "MINI_TEST_PROFILE_SET") || strings.Contains(log, "MINI_TEST_PROFILE_UNSET") ||
		strings.Contains(log, "synthetic") {
		t.Fatalf("log = %q, want only the name the profile set, and no value", log)
	}
}
