//go:build unix

package main

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/getfusi/mini/internal/testutil"
)

func TestInitFromAPipeImportsItsServers(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CODEX_HOME", "")
	configDir := t.TempDir()
	pipe := filepath.Join(t.TempDir(), "team.json")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	wrote := make(chan struct{})
	go func() {
		defer close(wrote)
		config := []byte(`{"mcpServers":{"search":{"url":"https://search.example/mcp"}}}`)
		// testutil.WriteFile fails with t.Fatal, which a goroutine can't call.
		if err := os.WriteFile(pipe, config, 0o600); err != nil { //fileiolint:allow see above
			t.Error(err)
		}
	}()
	failASecondReadInsteadOfHanging := time.AfterFunc(5*time.Second, func() { closeAnEnd(pipe, os.O_WRONLY) })
	t.Cleanup(func() {
		failASecondReadInsteadOfHanging.Stop()
		closeAnEnd(pipe, os.O_RDONLY)
		<-wrote
	})
	cmd := newInitCmd(&rootOptions{configDir: configDir})
	cmd.SetArgs([]string{"--from", pipe})

	out := testutil.CaptureStdout(t, func() {
		if err := cmd.Execute(); err != nil {
			t.Error(err)
		}
	})

	if _, err := os.Stat(filepath.Join(configDir, "servers", "search.yaml")); err != nil {
		t.Errorf("search.yaml not written: %v\n%s", err, out)
	}
}

func closeAnEnd(pipe string, flag int) {
	f, err := os.OpenFile(pipe, flag|syscall.O_NONBLOCK, 0)
	if err == nil {
		f.Close() //nolint:errcheck // opening was the point; nothing was written
	}
}
