//go:build test

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
	"github.com/getfusi/mini/internal/response"
	"github.com/getfusi/mini/internal/testutil"
	"github.com/getfusi/mini/internal/transport"
)

type resultOutputWriter struct {
	match string
	err   error
	buf   bytes.Buffer
}

func (w *resultOutputWriter) Write(p []byte) (int, error) {
	if w.match == "" || bytes.Contains(p, []byte(w.match)) {
		return 0, w.err
	}
	return w.buf.Write(p)
}

var errResultOutput = errors.New("result output failed")

func TestPrintToolTableReturnsFlushError(t *testing.T) {
	err := printToolTable(&resultOutputWriter{err: errResultOutput}, []transport.ToolDefinition{{Name: "tool"}})
	if !errors.Is(err, errResultOutput) {
		t.Fatalf("printToolTable error = %v, want wrapped writer error", err)
	}
}

func TestPrintToolDetailReturnsDirectWriteError(t *testing.T) {
	err := printToolDetail(&resultOutputWriter{err: errResultOutput}, transport.ToolDefinition{Name: "tool"})
	if !errors.Is(err, errResultOutput) {
		t.Fatalf("printToolDetail error = %v, want wrapped writer error", err)
	}
}

func TestRunListReturnsNoServersWriteError(t *testing.T) {
	err := runList(listParams{ConfigDir: t.TempDir(), Out: &resultOutputWriter{err: errResultOutput}}, nil)
	if !errors.Is(err, errResultOutput) {
		t.Fatalf("runList error = %v, want writer error", err)
	}
}

func TestRunListReturnsServerTableFlushError(t *testing.T) {
	dir := t.TempDir()
	configtest.WriteServer(t, dir, config.ServerConfig{Name: "server", Command: "cmd", Enabled: new(false)})
	err := runList(listParams{ConfigDir: dir, Out: &resultOutputWriter{err: errResultOutput}}, nil)
	if !errors.Is(err, errResultOutput) {
		t.Fatalf("runList error = %v, want server table writer error", err)
	}
}

func TestPrintStatusTableReturnsRowFlushError(t *testing.T) {
	disabled := false
	failed, err := printStatusTable(statusTableParams{
		Context: context.Background(),
		Out:     &resultOutputWriter{err: errResultOutput},
		Servers: config.Servers{Loaded: []config.ServerConfig{{Name: "disabled", Enabled: &disabled}}},
	})
	if !errors.Is(err, errResultOutput) {
		t.Fatalf("printStatusTable error = %v, want wrapped writer error", err)
	}
	if failed {
		t.Fatal("disabled server without projection errors reported unhealthy")
	}
}

func TestPrintCallOutputReturnsJSONEncodingError(t *testing.T) {
	var err error
	output := testutil.CaptureStdout(t, func() {
		err = printCallOutput(
			&response.Envelope{Data: map[string]any{"bad": make(chan int)}},
			callOutputJSON,
		)
	})
	var typeErr *json.UnsupportedTypeError
	if !errors.As(err, &typeErr) || !strings.Contains(err.Error(), "encode JSON response") {
		t.Fatalf("printCallOutput error = %v, want wrapped JSON encoding error", err)
	}
	if output != "" {
		t.Fatalf("encoding error printed output: %q", output)
	}
}
