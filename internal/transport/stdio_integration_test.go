//go:build integration

package transport

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/testutil"
)

func TestIntegrationStdioEnvironment_overlaysParent(t *testing.T) {
	t.Setenv("PATH", "/path/to/parent/bin")
	t.Setenv("MINI_ENV_BASE", "parent")
	t.Setenv("MINI_ENV_ADDED", "")
	for _, tc := range []struct {
		name  string
		env   []string
		base  string
		added string
	}{
		{name: "inheritsWithoutEntries", base: "parent"},
		{name: "addsWithoutLosingPath", env: []string{"MINI_ENV_ADDED=synthetic"}, base: "parent", added: "synthetic"},
		{name: "overridesParent", env: []string{"MINI_ENV_BASE=server"}, base: "server"},
		{name: "emptyOverride", env: []string{"MINI_ENV_BASE="}},
		{name: "lastOverrideWins", env: []string{"MINI_ENV_BASE=first", "MINI_ENV_BASE=last"}, base: "last"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			got := subprocessEnvironment(t, StdioCommand{Env: tc.env, Dir: dir})
			want := map[string]string{
				"PATH":           "/path/to/parent/bin",
				"PWD":            dir,
				"MINI_ENV_BASE":  tc.base,
				"MINI_ENV_ADDED": tc.added,
			}
			if !maps.Equal(got, want) {
				t.Fatalf("child environment = %v, want %v", got, want)
			}
		})
	}
}

func subprocessEnvironment(t *testing.T, command StdioCommand) map[string]string {
	t.Helper()
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	conn, err := startSubprocess(context.Background(), StdioCommand{
		Command: bin, Args: []string{"-test.run=^TestIntegrationStdioEnvironment_helper$", "--", "mini-env-helper"},
		Env: command.Env, Dir: command.Dir, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	raw, err := conn.Call(ctx, "environment", nil)
	if err != nil {
		t.Fatal(err)
	}
	return decodeEnvironment(t, raw)
}

func decodeEnvironment(t *testing.T, raw json.RawMessage) map[string]string {
	t.Helper()
	var env map[string]string
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatal(err)
	}
	return env
}

func TestIntegrationStdioEnvironment_helper(t *testing.T) {
	t.Parallel()
	if !slices.Contains(os.Args, "mini-env-helper") {
		return
	}
	scanner := NewScanner(os.Stdin)
	for scanner.Scan() {
		var req Request
		if err := json.Unmarshal(scanner.Bytes(), &req); err != nil {
			os.Exit(2)
		}
		sendResponse(os.Stdout, req.ID, map[string]string{
			"PATH": os.Getenv(
				"PATH",
			),
			"PWD":            os.Getenv("PWD"),
			"MINI_ENV_BASE":  os.Getenv("MINI_ENV_BASE"),
			"MINI_ENV_ADDED": os.Getenv("MINI_ENV_ADDED"),
		})
	}
	os.Exit(0)
}

const ignoresTermination = "trap '' TERM; echo ready >&2; exec sleep 60"

const answersOnceThenIgnoresStdin = `read -r _; echo '{"jsonrpc":"2.0","id":1,"result":{}}'; exec sleep 30`

func TestIntegrationStdioCallReturnsAtItsDeadlineWhenTheServerStopsReadingStdin(t *testing.T) {
	t.Parallel()
	conn := startShell(t, shellParams{script: answersOnceThenIgnoresStdin})
	if _, err := conn.Call(t.Context(), "ping", nil); err != nil {
		t.Fatal(err)
	}
	stdin := &writeStartSignal{pipe: conn.stdin, started: make(chan struct{})}
	conn.stdin = stdin
	fake := clock.NewFake()
	ctx, cancel := clock.WithTimeout(context.Background(), fake, 200*time.Millisecond)
	defer cancel()
	largerThanThePipeBuffer := json.RawMessage(`"` + strings.Repeat("x", 1<<20) + `"`)
	returned := testutil.RunInBackground(func() error {
		_, callErr := conn.Call(ctx, "ping", largerThanThePipeBuffer)
		return callErr
	})
	// A deadline that passes before the write starts is a plain cancellation, not the interrupted write.
	testutil.WaitForReceive(t, stdin.started, "the write to start")
	fake.Advance(200 * time.Millisecond)
	err := testutil.WaitForReceive(t, returned, "the Call writing to a server that stopped reading stdin")
	if !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("Call error = %v, want the interrupted write", err)
	}
	if !conn.IsClosed() {
		t.Fatal("a half-written request left the connection usable")
	}
}

type writeStartSignal struct {
	pipe    io.WriteCloser
	started chan struct{}
	once    sync.Once
}

func (s *writeStartSignal) Write(b []byte) (int, error) {
	s.once.Do(func() { close(s.started) })
	return s.pipe.Write(b)
}

func (s *writeStartSignal) Close() error { return s.pipe.Close() }

func (s *writeStartSignal) SetWriteDeadline(deadline time.Time) error {
	return s.pipe.(deadlineWriter).SetWriteDeadline(deadline)
}

func TestIntegrationStartSubprocess_prefixesUpstreamStderr(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("needs sh")
	}
	logs := &logSink{}
	conn, err := startSubprocess(context.Background(), StdioCommand{
		Command: "sh",
		Args:    []string{"-c", "echo from-upstream >&2"},
		Logger:  slog.New(logs),
		Clock:   clock.NewFake(),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() }) //nolint:errcheck // only reaps the child if the test fails first.
	testutil.WaitForReceive(t, conn.done, "the subprocess to exit")
	if err := conn.Close(); err != nil {
		t.Fatalf("subprocess failed: %v", err)
	}
	if !slices.Contains(logs.msgs, "[sh] from-upstream") {
		t.Fatalf("logged %q, want the upstream stderr with the command prefix", logs.msgs)
	}
}

func TestIntegrationStdioClose_killsAServerThatSpokeMCPButWontStopAndRepeatsItsResult(t *testing.T) {
	t.Parallel()
	fake := clock.NewFake()
	conn := startShell(t, shellParams{script: "trap '' TERM; " + answersOnceThenIgnoresStdin, clock: fake})
	if _, err := conn.Call(t.Context(), "ping", nil); err != nil {
		t.Fatal(err)
	}
	closed := testutil.RunInBackground(conn.Close)
	waitForTimers(t, fake, 1)
	fake.Advance(closedStdinGrace)
	waitForTimers(t, fake, 1)
	fake.Advance(sigtermGrace)
	first := testutil.WaitForReceive(t, closed, "Close to kill a server that ignores its closed stdin and SIGTERM")
	if second := conn.Close(); first == nil || fmt.Sprint(second) != fmt.Sprint(first) {
		t.Fatalf("Close = %v, then %v; want the kill reported both times", first, second)
	}
	if !conn.IsClosed() {
		t.Fatal("closed connection still reports healthy")
	}
}

func TestIntegrationStdioClose_letsAServerStopTheHelperItStarted(t *testing.T) {
	t.Parallel()
	stopsItsHelperOnceStdinCloses := `sleep 60 >/dev/null 2>&1 & helper=$!
		read -r _; echo '{"jsonrpc":"2.0","id":1,"result":'$helper'}'
		cat >/dev/null; kill $helper; wait $helper; exit 0`
	conn := startShell(t, shellParams{script: stopsItsHelperOnceStdinCloses})
	helperPID, err := conn.Call(t.Context(), "ping", nil)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(string(helperPID))
	if err != nil {
		t.Fatal(err)
	}
	helper, err := os.FindProcess(pid)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { helper.Kill() })
	// The clock never advances, so this also hangs if Close waits longer than the server needs.
	closed := testutil.RunInBackground(conn.Close)
	if err := testutil.WaitForReceive(t, closed, "the server to exit"); err != nil {
		t.Errorf("Close = %v, want the server's own successful exit", err)
	}
	if err := helper.Signal(syscall.Signal(0)); !errors.Is(err, os.ErrProcessDone) {
		t.Fatalf("signalling the helper = %v, want it gone with its server", err)
	}
}

func TestIntegrationStdioClose_terminatesAServerThatSpokeMCPAndIgnoresItsClosedStdin(t *testing.T) {
	t.Parallel()
	fake := clock.NewFake()
	conn := startShell(t, shellParams{script: answersOnceThenIgnoresStdin, clock: fake})
	if _, err := conn.Call(t.Context(), "ping", nil); err != nil {
		t.Fatal(err)
	}
	closed := testutil.RunInBackground(conn.Close)
	waitForTimers(t, fake, 1)
	fake.Advance(closedStdinGrace)
	// The clock stays short of sigtermGrace, so only SIGTERM can end the server.
	err := testutil.WaitForReceive(t, closed, "the server to be terminated")
	if !strings.Contains(fmt.Sprint(err), syscall.SIGTERM.String()) {
		t.Fatalf("Close = %v, want the server ended by SIGTERM", err)
	}
}

func TestIntegrationStdioClose_letsASilentServerFinishOnceItsStdinCloses(t *testing.T) {
	t.Parallel()
	conn := startShell(t, shellParams{script: "cat >/dev/null; exit 0"})
	closed := testutil.RunInBackground(conn.Close)
	if err := testutil.WaitForReceive(t, closed, "the silent server to finish"); err != nil {
		t.Fatalf("Close = %v, want the server's own successful exit", err)
	}
}

func TestIntegrationStdioClose_terminatesASilentServerThatIgnoresItsClosedStdin(t *testing.T) {
	t.Parallel()
	fake := clock.NewFake()
	conn := startShell(t, shellParams{script: "exec sleep 60", clock: fake})
	closed := testutil.RunInBackground(conn.Close)
	waitForTimers(t, fake, 1)
	fake.Advance(closedStdinGrace)
	testutil.WaitForReceive(t, closed, "Close to stop waiting")
	// The clock stays short of installFinishLimit, so only SIGTERM can end the server.
	testutil.WaitForReceive(t, conn.stderr.done, "the server to be terminated")
}

func TestIntegrationStdioClose_whileMiniKeepsRunningKillsASilentServerAtTheLimit(t *testing.T) {
	t.Parallel()
	fake := clock.NewFake()
	logs := &gatedLog{writing: make(chan struct{}, 1), release: make(chan struct{})}
	close(logs.release)
	conn := startShell(t, shellParams{script: ignoresTermination, clock: fake, logs: logs, longLived: true})
	testutil.WaitForReceive(t, logs.writing, "the server to ignore SIGTERM")
	closed := testutil.RunInBackground(conn.Close)
	waitForTimers(t, fake, 1)
	fake.Advance(closedStdinGrace)
	if err := testutil.WaitForReceive(t, closed, "Close to stop waiting"); !errors.Is(err, errStillRunning) {
		t.Fatalf("Close = %v, want errStillRunning", err)
	}
	waitForTimers(t, fake, 1)
	fake.Advance(installFinishLimit)
	testutil.WaitForReceive(t, conn.stderr.done, "the server to be killed at the limit")
}

func TestIntegrationStdioClose_inAOneShotCommandReturnsOnlyOnceASilentServerIsKilled(t *testing.T) {
	t.Parallel()
	fake := clock.NewFake()
	logs := &gatedLog{writing: make(chan struct{}, 1), release: make(chan struct{})}
	close(logs.release)
	conn := startShell(t, shellParams{script: ignoresTermination, clock: fake, logs: logs})
	testutil.WaitForReceive(t, logs.writing, "the server to ignore SIGTERM")
	closed := testutil.RunInBackground(conn.Close)
	waitForTimers(t, fake, 1)
	fake.Advance(closedStdinGrace)
	waitForTimers(t, fake, 1)
	select {
	case <-closed:
		t.Fatal("Close returned while the server was still running")
	default:
	}
	fake.Advance(oneShotFinishLimit)
	testutil.WaitForReceive(t, closed, "Close to kill the server")
	if conn.cmd.ProcessState == nil {
		t.Fatal("Close returned before the server was reaped")
	}
}

func TestIntegrationStdioServer_canStillWriteToStderrOnceMinisEndIsGone(t *testing.T) {
	t.Parallel()
	conn := startShell(t, shellParams{script: "cat >/dev/null; echo warning >&2"})
	conn.stderr.pipe.Close()
	testutil.WaitForReceive(t, conn.stderr.done, "mini to stop reading stderr")
	closed := testutil.RunInBackground(conn.Close)
	if err := testutil.WaitForReceive(t, closed, "the server to exit"); err != nil {
		t.Fatalf("server exit = %v, want its write to stderr to succeed", err)
	}
}

func TestIntegrationStdioClose_returnsWhenAChildOfTheServerHoldsItsOutput(t *testing.T) {
	t.Parallel()
	fake := clock.NewFake()
	answersOnceBesideAChild := `read -r _; sleep 10 & echo '{"jsonrpc":"2.0","id":1,"result":{}}'; exec sleep 30`
	conn := startShell(t, shellParams{script: answersOnceBesideAChild, clock: fake})
	if _, err := conn.Call(t.Context(), "ping", nil); err != nil {
		t.Fatal(err)
	}
	closed := testutil.RunInBackground(conn.Close)
	waitForTimers(t, fake, 1)
	fake.Advance(closedStdinGrace) // SIGTERM ends the server, not its child
	waitForTimers(t, fake, 2)
	fake.Advance(outputDrainLimit)
	testutil.WaitForReceive(t, closed, "Close to stop reading the output the server's child holds")
}

func TestIntegrationStdioClose_returnsWhenAnOutputReaderIsBlockedLogging(t *testing.T) {
	t.Parallel()
	t.Run("stdout", func(t *testing.T) { checkCloseWithBlockedLog(t, "echo banner") })
	t.Run("stderr", func(t *testing.T) { checkCloseWithBlockedLog(t, "echo warning >&2") })
}

func checkCloseWithBlockedLog(t *testing.T, script string) {
	t.Helper()
	fake := clock.NewFake()
	logs := &gatedLog{writing: make(chan struct{}, 1), release: make(chan struct{})}
	conn := startShell(t, shellParams{script: script, clock: fake, logs: logs})
	t.Cleanup(func() {
		close(logs.release)
		testutil.WaitForReceive(t, conn.stdoutDrained, "the stdout reader to finish")
		testutil.WaitForReceive(t, conn.stderr.done, "the stderr reader to finish")
	})
	testutil.WaitForReceive(t, logs.writing, "the upstream output to block in the logger")
	closed := testutil.RunInBackground(conn.Close)
	waitForTimers(t, fake, 2)
	fake.Advance(outputDrainLimit)
	if err := testutil.WaitForReceive(t, closed, "Close to return with the log write still blocked"); err != nil {
		t.Fatalf("Close = %v, want the server's successful exit", err)
	}
}

func TestIntegrationStdioClose_returnsWhenTheToolChangeListenerIsBlockedLogging(t *testing.T) {
	t.Parallel()
	logs := &gatedLog{writing: make(chan struct{}, 1), release: make(chan struct{})}
	refusesToListen := `read -r _; echo '{"jsonrpc":"2.0","id":1,"error":{"code":-32601,"message":"no"}}'; cat >/dev/null`
	conn := startShell(t, shellParams{script: refusesToListen, logs: logs})
	conn.setModern(ModernVersions[0])
	conn.startSubscriptionListener(t.Context())
	t.Cleanup(func() {
		close(logs.release)
		testutil.WaitForReceive(t, conn.listenDone, "the listener to finish")
	})
	testutil.WaitForReceive(t, logs.writing, "the refused subscription to block in the logger")
	closed := testutil.RunInBackground(conn.Close)
	testutil.WaitForReceive(t, closed, "Close to return with the log write still blocked")
}

func TestIntegrationStdioClose_logsWhatTheServerWroteAsItExited(t *testing.T) {
	t.Parallel()
	fake := clock.NewFake()
	logs := &gatedLog{writing: make(chan struct{}, 2), release: make(chan struct{})}
	conn := startShell(t, shellParams{script: "echo first >&2; cat >/dev/null; echo last >&2", clock: fake, logs: logs})
	release := sync.OnceFunc(func() { close(logs.release) })
	t.Cleanup(release) // if the test fails first, the cleanup's Close would wait for the log forever
	testutil.WaitForReceive(t, logs.writing, "the first line")
	closed := testutil.RunInBackground(conn.Close)
	waitForTimers(t, fake, 2) // Close's grace period and the drain timer for stdout and stderr after exit.
	release()
	testutil.WaitForReceive(t, closed, "Close")
	if want := []string{"[sh] first", "[sh] last"}; !slices.Equal(logs.msgs, want) {
		t.Fatalf("logged %q, want %q", logs.msgs, want)
	}
}

type gatedLog struct {
	logSink
	writing chan struct{}
	release chan struct{}
}

func (g *gatedLog) Handle(ctx context.Context, r slog.Record) error {
	g.writing <- struct{}{}
	<-g.release
	return g.logSink.Handle(ctx, r)
}

type shellParams struct {
	script string
	logs   slog.Handler
	clock  clock.Clock

	longLived bool
}

func startShell(t *testing.T, p shellParams) *StdioConnection {
	t.Helper()
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("needs sh")
	}
	if p.logs == nil {
		p.logs = slog.DiscardHandler
	}
	if p.clock == nil {
		p.clock = clock.NewFake()
	}
	conn, err := startSubprocess(context.Background(), StdioCommand{
		Command: "sh", Args: []string{"-c", p.script}, Logger: slog.New(p.logs), Clock: p.clock, LongLived: p.longLived,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		conn.cmd.Process.Kill()
		conn.Close()
	})
	return conn
}

func waitForTimers(t *testing.T, fake *clock.Fake, n int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := fake.BlockUntilContext(ctx, n); err != nil {
		t.Fatal("mini isn't waiting for the server:", err)
	}
}
