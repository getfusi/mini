//go:build test

package transport

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os/exec"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/testutil"
)

func makePipeConn(t *testing.T) (conn *StdioConnection, serverW *io.PipeWriter, serverR io.Reader) {
	t.Helper()
	srvOutR, srvOutW := io.Pipe()
	connOutR, connOutW := io.Pipe()
	conn = newConn(newStdioConnParams{
		cmd: new(exec.Cmd), stdin: connOutW, stdout: srvOutR,
		logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	go conn.readLoop(context.Background())
	t.Cleanup(func() {
		conn.closeDone()
		connOutW.Close()
		srvOutW.Close()
		srvOutR.Close()
		connOutR.Close()
	})
	return conn, srvOutW, connOutR
}

func sendResponse(w io.Writer, id any, result any) {
	raw, _ := json.Marshal(result)
	line, _ := json.Marshal(map[string]any{
		"jsonrpc": JsonRPCVersion, "id": id, "result": json.RawMessage(raw),
	})
	fmt.Fprintf(w, "%s\n", line)
}

func newWriteOnlyConn(stdin io.WriteCloser) *StdioConnection {
	return newConn(newStdioConnParams{
		cmd: new(exec.Cmd), stdin: stdin, stdout: io.NopCloser(strings.NewReader("")),
		logger: slog.New(slog.DiscardHandler),
	})
}

type discardWriteCloser struct{ io.Writer }

func (discardWriteCloser) Close() error { return nil }

type failingWriteCloser struct{}

func (failingWriteCloser) Write([]byte) (int, error) { return 0, errors.New("broken pipe") }
func (failingWriteCloser) Close() error              { return nil }

func TestStartSubprocessReportsAMissingCommand(t *testing.T) {
	_, err := startSubprocess(context.Background(), StdioCommand{
		Command: "mini-no-such-command",
		Logger:  slog.New(slog.DiscardHandler),
	})
	testutil.ErrorContains(t, err, "start mini-no-such-command")
}

func TestStdioCallWhoseUpstreamStopsAnsweringIsAConnectionError(t *testing.T) {
	conn, serverW, serverR := makePipeConn(t)
	seen := scriptStdioUpstream(serverW, serverR, noReply)
	result := testutil.RunInBackground(func() error {
		_, err := conn.Call(t.Context(), "tools/call", json.RawMessage(`{}`))
		return err
	})
	testutil.WaitForReceive(t, seen, "the call to reach the upstream")
	serverW.Close()
	err := testutil.WaitForReceive(t, result, "the call to fail with its upstream gone")
	if !IsConnectionError(err) || err.Error() != "connection closed" {
		t.Fatalf("Call to an upstream whose output ended = %v, want the connection error \"connection closed\"", err)
	}
}

func TestStdioCallPastItsCallersDeadlineKeepsTheConnection(t *testing.T) {
	conn, serverW, serverR := makePipeConn(t)
	ignoreCancelNotice := noReply
	seen := scriptStdioUpstream(serverW, serverR, noReply, ignoreCancelNotice, replyResult(serverW, map[string]any{}))
	ctx := newExpiringContext()
	result := testutil.RunInBackground(func() error {
		_, err := conn.Call(ctx, "tools/call", json.RawMessage(`{}`))
		return err
	})
	testutil.WaitForReceive(t, seen, "the call to reach the upstream")
	ctx.expire()
	err := testutil.WaitForReceive(t, result, "the call to give up at its deadline")
	if !errors.Is(err, context.DeadlineExceeded) || IsConnectionError(err) {
		t.Fatalf("Call past its deadline = %v, want context.DeadlineExceeded, not a connection error", err)
	}
	if _, err := conn.Call(t.Context(), "tools/call", json.RawMessage(`{}`)); err != nil {
		t.Fatalf("the next call on the same connection = %v, want success", err)
	}
}

type expiringContext struct {
	context.Context
	done chan struct{}
}

func newExpiringContext() expiringContext {
	return expiringContext{Context: context.Background(), done: make(chan struct{})}
}

func (c expiringContext) expire()               { close(c.done) }
func (c expiringContext) Done() <-chan struct{} { return c.done }

func (c expiringContext) Err() error {
	select {
	case <-c.done:
		return context.DeadlineExceeded
	default:
		return nil
	}
}

func TestNewScanner_readsUpToMaxMessageBytes(t *testing.T) {
	for _, tc := range []struct {
		name    string
		size    int
		wantErr error
	}{
		{name: "exactly MaxMessageBytes is read", size: MaxMessageBytes},
		{name: "one byte more is refused", size: MaxMessageBytes + 1, wantErr: bufio.ErrTooLong},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scanner := NewScanner(strings.NewReader(strings.Repeat("x", tc.size) + "\n"))
			read := scanner.Scan()
			if read != (tc.wantErr == nil) || !errors.Is(scanner.Err(), tc.wantErr) {
				t.Fatalf("Scan of a %d-byte line = %v, %v; want error %v", tc.size, read, scanner.Err(), tc.wantErr)
			}
			if read && len(scanner.Bytes()) != tc.size {
				t.Fatalf("read %d bytes, want %d", len(scanner.Bytes()), tc.size)
			}
		})
	}
}
