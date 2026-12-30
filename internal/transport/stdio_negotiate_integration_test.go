//go:build integration

package transport

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/testutil"
)

func TestIntegrationStdioModernProcessNegotiatesListsAndCalls(t *testing.T) {
	conn := connectProtocolHelper(t, helperModern)
	if got := conn.negotiatedModernVersion(); got != ModernVersions[0] {
		t.Fatalf("negotiated version = %q, want modern %q", got, ModernVersions[0])
	}
	toolList, err := conn.ListTools(context.Background())
	if err != nil {
		t.Fatalf("tools/list: %v", err)
	}
	wantSchema := `{"type":"object","properties":{"ok":{"type":"boolean"}}}`
	if len(toolList.Tools) != 1 || string(toolList.Tools[0].OutputSchema) != wantSchema {
		t.Fatalf("modern tools = %+v", toolList.Tools)
	}
	raw, err := conn.Call(context.Background(), "tools/call", json.RawMessage(`{"name":"modern_tool","arguments":{}}`))
	if err != nil {
		t.Fatalf("tools/call: %v", err)
	}
	if string(raw) != `{"content":[{"type":"text","text":"modern"}],"structuredContent":{"ok":true}}` {
		t.Fatalf("modern result = %s", raw)
	}
}

func TestIntegrationStdioProbeExitGetsOneLegacyReplacement(t *testing.T) {
	for _, mode := range []string{helperExitOnProbeOnce, helperReplyThenExitOnProbeOnce} {
		t.Run(mode, func(t *testing.T) {
			command, starts := countedProtocolHelper(t, mode)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			conn, err := NewStdioConnection(ctx, command)
			if err != nil {
				t.Fatalf("connect after probe exit: %v", err)
			}
			defer func() { _ = conn.Close() }()
			if _, callErr := conn.Call(ctx, "ping", nil); callErr != nil {
				t.Fatalf("ping replacement: %v", callErr)
			}
			if got := helperStarts(t, starts); got != 2 {
				t.Fatalf("helper process starts = %d, want one initial process and one replacement", got)
			}
		})
	}
}

func TestIntegrationStdioServerThatStartsSlowlyConnectsOnItsFirstProcess(t *testing.T) {
	command, starts := countedProtocolHelper(t, helperStartsSlowly)
	marker := t.TempDir() + "/discovered"
	command.Env = append(command.Env, "MINI_STDIO_DISCOVERED="+marker)
	fake := clock.NewFake()
	command.Clock = fake
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var conn *StdioConnection
	connected := testutil.RunInBackground(func() (err error) {
		conn, err = NewStdioConnection(ctx, command)
		return err
	})
	waitForHelperMarker(t, marker)
	fake.Advance(stdioDiscoveryTimeout)
	if err := testutil.WaitForReceive(t, connected, "the connect after the probe timed out"); err != nil {
		t.Fatalf("connect to a server that answers the probe late: %v", err)
	}
	defer func() { _ = conn.Close() }()
	toolList, err := conn.ListTools(ctx)
	if err != nil || len(toolList.Tools) != 1 || toolList.Tools[0].Name != "modern_tool" {
		t.Fatalf("tools/list = %+v, %v", toolList.Tools, err)
	}
	if got := helperStarts(t, starts); got != 1 {
		t.Fatalf("helper process starts = %d, want only the first process", got)
	}
}

func TestIntegrationStdioServerThatNeverAnswersFailsAtTheDeadlineWithoutARestart(t *testing.T) {
	command, starts := countedProtocolHelper(t, helperNeverAnswers)
	ctx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
	defer cancel()
	_, err := NewStdioConnection(ctx, command)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("connect error = %v, want the caller's deadline", err)
	}
	if got := helperStarts(t, starts); got != 1 {
		t.Fatalf("helper process starts = %d, want no restart of a silent process", got)
	}
}

func TestIntegrationStdioCallerCancellationDuringUnansweredProbeDoesNotReplace(t *testing.T) {
	command, starts := countedProtocolHelper(t, helperNeverAnswers)
	marker := t.TempDir() + "/discovered"
	command.Env = append(command.Env, "MINI_STDIO_DISCOVERED="+marker)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := testutil.RunInBackground(func() error {
		_, err := NewStdioConnection(ctx, command)
		return err
	})
	waitForHelperMarker(t, marker)
	cancel()
	if err := testutil.WaitForReceive(t, result, "the cancelled connect"); !errors.Is(err, context.Canceled) {
		t.Fatalf("connect error = %v, want context.Canceled", err)
	}
	if got := helperStarts(t, starts); got != 1 {
		t.Fatalf("helper process starts = %d, want no replacement after cancellation", got)
	}
}

func TestIntegrationStdioStartupCrashFailsOnceWithTheOriginalExit(t *testing.T) {
	command, starts := countedProtocolHelper(t, helperCrash)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := NewStdioConnection(ctx, command)
	if err == nil || !strings.Contains(err.Error(), "upstream exited (exit status 1) during setup") {
		t.Fatalf("connect to a crashing server: %v, want the original exit named", err)
	}
	if got := helperStarts(t, starts); got != 2 {
		t.Fatalf("helper process starts = %d, want one replacement and no more", got)
	}
}

func TestIntegrationStdioCommandPrintingTextAndExitingSaysItIsNotMCP(t *testing.T) {
	for _, mode := range []string{
		helperPrintsTextThenExits, helperPrintsJSONLogThenExits,
		helperPrintsTextOnFirstStartOnly, helperPrintsTextOnRestartOnly,
	} {
		t.Run(mode, func(t *testing.T) {
			command, _ := countedProtocolHelper(t, mode)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_, err := NewStdioConnection(ctx, command)
			if !errors.Is(err, ErrNotMCPOutput) || !strings.Contains(err.Error(), "exited (exit status 4)") {
				t.Fatalf(
					"connect = %v, want it to say the command printed text that isn't MCP and the restart exited 4",
					err,
				)
			}
			if strings.Contains(err.Error(), "hello") || strings.Contains(err.Error(), "starting") {
				t.Fatalf("connect error %q repeats the command's output, which can hold its secrets", err)
			}
		})
	}
}

func TestIntegrationStdioTextReadOnlyAfterTheCommandExitedStillSaysItIsNotMCP(t *testing.T) {
	command, _ := countedProtocolHelper(t, helperPrintsTextOnFirstStartOnly)
	exited := make(chan struct{})
	command.Clock = &drainSignalClock{Clock: clock.System(), exited: exited}
	conn, err := launchWithoutReading(context.Background(), command)
	if err != nil {
		t.Fatal(err)
	}
	conn.stdin = failingWriteCloser{}
	go func() {
		<-exited
		conn.readLoop(context.Background())
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err = conn.negotiate(ctx)
	if !errors.Is(err, ErrNotMCPOutput) || !strings.Contains(err.Error(), "exited (exit status 4)") {
		t.Fatalf("connect = %v, want it to say the command printed text that isn't MCP", err)
	}
}

type drainSignalClock struct {
	clock.Clock
	exited chan struct{}
	once   sync.Once
}

func (c *drainSignalClock) After(d time.Duration) <-chan time.Time {
	if d == outputDrainLimit { // mini starts this timer once it has seen the process exit
		c.once.Do(func() { close(c.exited) })
	}
	return c.Clock.After(d)
}

func TestIntegrationStdioSlowStartAfterPrintingTextIsATimeout(t *testing.T) {
	command, _ := countedProtocolHelper(t, helperPrintsTextThenWaits)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_, err := NewStdioConnection(ctx, command)
	if !errors.Is(err, context.DeadlineExceeded) || !errors.Is(err, ErrPrintedNonMCP) ||
		errors.Is(err, ErrNotMCPOutput) {
		t.Fatalf("connect = %v, want a timeout with a hint that it printed text, not a verdict that it isn't MCP", err)
	}
}

func TestIntegrationStdioBannerThenAnMCPRefusalKeepsTheRefusal(t *testing.T) {
	command, _ := countedProtocolHelper(t, helperBannerThenRejects)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := NewStdioConnection(ctx, command)
	if errors.Is(err, ErrNotMCPOutput) || !strings.Contains(err.Error(), "modern discovery rejected") {
		t.Fatalf("connect = %v, want the server's own refusal, since it spoke MCP", err)
	}
}

func TestIntegrationStdioBannerBeforeMCPStillConnects(t *testing.T) {
	conn := connectProtocolHelper(t, helperBannerThenModern)
	if _, err := conn.ListTools(context.Background()); err != nil {
		t.Fatalf("tools/list after a stdout banner: %v", err)
	}
}

func countedProtocolHelper(t *testing.T, mode string) (command StdioCommand, starts string) {
	t.Helper()
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	starts = t.TempDir() + "/starts"
	command = protocolHelperCommand(bin, mode)
	command.Env = append(command.Env, "MINI_STDIO_STARTS="+starts)
	return command, starts
}

func connectProtocolHelper(t *testing.T, mode string) *StdioConnection {
	t.Helper()
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	conn, err := NewStdioConnection(context.Background(), protocolHelperCommand(bin, mode))
	if err != nil {
		t.Fatalf("connect %s helper: %v", mode, err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func helperStarts(t *testing.T, path string) int {
	t.Helper()
	starts, err := countHelperStarts(path)
	if err != nil {
		t.Fatal(err)
	}
	return starts
}

func protocolHelperCommand(bin, mode string) StdioCommand {
	return StdioCommand{
		Command: bin,
		Args:    []string{"-test.run=^TestIntegrationStdioProtocolHelper$", "--", "stdio-protocol-helper", mode},
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
}

const (
	helperModern                     = "modern"
	helperExitOnProbeOnce            = "exit-on-probe-once"
	helperReplyThenExitOnProbeOnce   = "reply-then-exit-on-probe-once"
	helperStartsSlowly               = "starts-slowly"
	helperNeverAnswers               = "never-answers"
	helperCrash                      = "crash"
	helperPrintsTextThenWaits        = "prints-text-then-waits"
	helperPrintsTextThenExits        = "prints-text-then-exits"
	helperBannerThenModern           = "banner-then-modern"
	helperBannerThenRejects          = "banner-then-rejects"
	helperPrintsJSONLogThenExits     = "prints-json-log-then-exits"
	helperPrintsTextOnFirstStartOnly = "prints-text-on-first-start-only"
	helperPrintsTextOnRestartOnly    = "prints-text-on-restart-only"
)

func TestIntegrationStdioProtocolHelper(t *testing.T) {
	mode := integrationHelperMode("stdio-protocol-helper")
	if mode == "" {
		return
	}
	starts := os.Getenv("MINI_STDIO_STARTS")
	if starts != "" {
		appendHelperStart(starts)
	}
	if mode == helperCrash {
		os.Exit(1)
	}
	firstStart := false
	if starts != "" {
		count, err := countHelperStarts(starts)
		firstStart = err == nil && count == 1
	}
	printBanner(mode, firstStart)
	var lateProbe *Request
	scanner := NewScanner(os.Stdin)
	for scanner.Scan() {
		var request Request
		if err := json.Unmarshal(scanner.Bytes(), &request); err != nil {
			os.Exit(2)
		}
		if request.Method == "server/discover" {
			markHelperFile(os.Getenv("MINI_STDIO_DISCOVERED"))
		}
		if mode == helperNeverAnswers {
			continue
		}
		if mode == helperStartsSlowly && request.Method == "server/discover" {
			lateProbe = &request
			continue
		}
		if lateProbe != nil {
			answerProtocolRequest(mode, firstStart, *lateProbe)
			lateProbe = nil
		}
		answerProtocolRequest(mode, firstStart, request)
	}
	os.Exit(0)
}

func printBanner(mode string, firstStart bool) {
	exitCode := 4 // the restarted process exits differently, so a test can tell whose exit status is reported
	if firstStart {
		exitCode = 3
	}
	switch mode {
	case helperPrintsTextThenWaits:
		fmt.Println("hello")
		io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	case helperPrintsTextThenExits:
		fmt.Println("hello")
		os.Exit(exitCode)
	case helperPrintsJSONLogThenExits:
		fmt.Println(`{"level":"info","msg":"starting"}`)
		os.Exit(exitCode)
	case helperPrintsTextOnFirstStartOnly, helperPrintsTextOnRestartOnly:
		if firstStart == (mode == helperPrintsTextOnFirstStartOnly) {
			fmt.Println("hello")
		}
		os.Exit(exitCode)
	case helperBannerThenModern, helperBannerThenRejects:
		fmt.Println("server ready")
	}
}

func answerProtocolRequest(mode string, firstStart bool, request Request) {
	switch request.Method {
	case "server/discover":
		answerProtocolProbe(mode, firstStart, request)
	case "initialize":
		sendResponse(os.Stdout, request.ID, InitializeResult{ProtocolVersion: LatestLegacyVersion})
	case "tools/list":
		sendResponse(os.Stdout, request.ID, ToolsListResult{Tools: []ToolDefinition{{
			Name:         "modern_tool",
			OutputSchema: json.RawMessage(`{"type":"object","properties":{"ok":{"type":"boolean"}}}`),
		}}})
	case "tools/call":
		sendResponse(os.Stdout, request.ID,
			json.RawMessage(`{"content":[{"type":"text","text":"modern"}],"structuredContent":{"ok":true}}`))
	case "ping":
		sendResponse(os.Stdout, request.ID, json.RawMessage(`{}`))
	}
}

func answerProtocolProbe(mode string, firstStart bool, request Request) {
	if mode == helperModern || mode == helperBannerThenModern {
		sendResponse(os.Stdout, request.ID, DiscoverResult{SupportedVersions: ModernVersions})
		return
	}
	if firstStart && mode == helperExitOnProbeOnce {
		os.Exit(0)
	}
	if mode == helperBannerThenRejects {
		writeRPCError(rpcErrorParams{Writer: os.Stdout, ID: request.ID, Code: CodeHeaderMismatch, Message: "rejected"})
		return
	}
	writeRPCError(rpcErrorParams{
		Writer:  os.Stdout,
		ID:      request.ID,
		Code:    CodeMethodNotFound,
		Message: "legacy",
		Data:    nil,
	})
	if firstStart && mode == helperReplyThenExitOnProbeOnce {
		os.Exit(0)
	}
}

func waitForHelperMarker(t *testing.T, path string) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		if _, err := os.Stat(path); err == nil {
			return
		}
		select {
		case <-ticker.C:
		case <-deadline:
			t.Fatalf("helper did not create marker %q", path)
		}
	}
}

func markHelperFile(path string) {
	if path == "" {
		return
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		os.Exit(2)
	}
	if err := file.Close(); err != nil {
		os.Exit(2)
	}
}

func integrationHelperMode(marker string) string {
	for i, arg := range os.Args {
		if arg == marker && i+1 < len(os.Args) {
			return os.Args[i+1]
		}
	}
	return ""
}

func appendHelperStart(path string) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		os.Exit(2)
	}
	fmt.Fprintln(file, "start")
	file.Close()
}

func countHelperStarts(path string) (int, error) {
	file, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer func() { _ = file.Close() }()
	contents, err := io.ReadAll(file)
	return strings.Count(string(contents), "start\n"), err
}
