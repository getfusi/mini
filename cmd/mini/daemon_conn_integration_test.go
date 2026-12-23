//go:build integration

package main

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/getfusi/mini/internal/daemon"
	"github.com/getfusi/mini/internal/testutil"
)

type terminalMock struct {
	t     *testing.T
	mode  string
	calls atomic.Int32
}

func (m *terminalMock) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == daemon.ServerToolsPath {
		if m.mode == "old" {
			w.WriteHeader(404)
			return
		}
		w.Write([]byte(`[]`))
		return //nolint:errcheck // The client asserts the response.
	}
	m.calls.Add(1)
	body, err := io.ReadAll(r.Body)
	if err != nil || !strings.Contains(string(body), "9007199254740993") {
		m.t.Error("arguments changed", string(body), err)
	}
	switch m.mode {
	case "conflict":
		w.WriteHeader(409)
	case "lost":
		dropTerminalAnswer(w)
	default:
		w.Write([]byte(`{"content":[],"isError":true}`)) //nolint:errcheck // The client asserts the response.
	}
}

func dropTerminalAnswer(w http.ResponseWriter) {
	h, ok := w.(http.Hijacker)
	if !ok {
		return
	}
	c, _, err := h.Hijack()
	if err == nil {
		c.Close()
	} //nolint:errcheck // Closing the socket simulates a lost answer.
}

func TestIntegrationDaemonConnection_commitsOnceAndClassifiesLostAnswers(t *testing.T) {
	for _, mode := range []string{"old", "conflict", "lost", "success"} {
		t.Run(mode, func(t *testing.T) {
			socket := daemon.SocketPath(testutil.ShortTempDir(t))
			mock := &terminalMock{t: t, mode: mode}
			testutil.StartUnixServer(t, socket, mock.ServeHTTP)
			conn, err := (&daemonConn{socket: socket}).prepare(t.Context())
			if mode == "old" {
				if conn != nil || err != nil || mock.calls.Load() != 0 {
					t.Fatal("old mini didn't decline")
				}
				return
			}
			if err != nil || conn == nil {
				t.Fatal(err)
			}
			raw, err := conn.Call(
				t.Context(),
				"tools/call",
				json.RawMessage(`{"name":"op","arguments":{"id":9007199254740993}}`),
			)
			mock.checkAnswer(raw, err)
		})
	}
}

func TestIntegrationDaemonConnection_failedDialAfterPreparation(t *testing.T) {
	c := &daemonConn{socket: daemon.SocketPath(testutil.ShortTempDir(t))}
	_, err := c.Call(t.Context(), "tools/call", json.RawMessage(`{"name":"op"}`))
	if err == nil || err.Error() != "mini didn't send the call; try again" {
		t.Fatal(err)
	}
}

func (m *terminalMock) checkAnswer(raw json.RawMessage, err error) {
	t, mode, mock := m.t, m.mode, m
	if mock.calls.Load() != 1 {
		t.Fatal("dispatch count", mock.calls.Load())
	}
	if mode == "success" {
		if err != nil || string(raw) != `{"content":[],"isError":true}` {
			t.Fatal(string(raw), err)
		}
		return
	}
	want := "lost mini before it answered; the call may have run, so check before you repeat it"
	if mode == "conflict" {
		want = "mini didn't send the call; try again"
	}
	if err == nil || err.Error() != want {
		t.Fatal(err)
	}
}
