package transport

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/getfusi/mini/internal/clock"
)

type StdioConnection struct {
	cmd           *exec.Cmd
	stdin         io.WriteCloser
	stdout        io.Closer
	stdoutDrained chan struct{}
	stderr        *stderrCopy
	scanner       *bufio.Scanner
	pending       pendingMap
	nextID        atomic.Int64
	done          chan struct{}
	closeDoneOnce sync.Once
	shutdownOnce  sync.Once
	waitErr       error
	logger        *slog.Logger
	command       StdioCommand
	clock         clock.Clock
	modernVersion atomic.Pointer[string]
	sawNonMCPLine atomic.Bool
	sawMCPMessage atomic.Bool
	writeGate     chan struct{} // not a mutex, so a cancelled writer can stop waiting
	listenMu      sync.Mutex
	listen        *stdioSubscription
	listenCancel  context.CancelFunc
	listenDone    chan struct{}
	toolsChanged  toolsChangedNotifier
}

type StdioCommand struct {
	Command string
	Args    []string
	Env     []string
	Dir     string
	Logger  *slog.Logger
	Clock   clock.Clock
	// LongLived means mini keeps running after Close, so Close needn't wait for a silent server to stop.
	LongLived bool
}

func NewStdioConnection(ctx context.Context, p StdioCommand) (*StdioConnection, error) {
	c, err := startSubprocess(context.WithoutCancel(ctx), p)
	if err != nil {
		return nil, err
	}
	return c.negotiate(ctx)
}

func startSubprocess(ctx context.Context, p StdioCommand) (*StdioConnection, error) {
	c, err := launch(ctx, p)
	if err != nil {
		return nil, err
	}
	go c.readLoop(ctx)
	return c, nil
}

func launch(ctx context.Context, p StdioCommand) (*StdioConnection, error) {
	cmd := exec.CommandContext(ctx, p.Command, p.Args...)
	cmd.Dir = p.Dir
	if len(p.Env) > 0 {
		cmd.Env = append(cmd.Environ(), p.Env...)
	}
	pipes, err := cmdPipes(cmd)
	if err != nil {
		return nil, err
	}
	stderr, err := startCopyingStderr(cmd, &prefixWriter{logger: p.Logger, prefix: "[" + p.Command + "] "})
	pipes.processStdout.Close() //nolint:errcheck // only the process writes to it
	if err != nil {
		pipes.stdout.Close() //nolint:errcheck // nothing was written to it
		return nil, explainStartFailure(p.Command, err)
	}
	c := newConn(newStdioConnParams{cmd: cmd, stdin: pipes.stdin, stdout: pipes.stdout, logger: p.Logger})
	c.stderr = stderr
	c.command = p
	if p.Clock != nil {
		c.clock = p.Clock
	}
	return c, nil
}

var errFolderGone = errors.New(
	"the folder this chat was started in no longer exists; start a new chat in a folder that does",
)

func explainStartFailure(command string, err error) error {
	if isMissingFolder(err) {
		return errFolderGone
	}
	return fmt.Errorf("start %s: %w", command, err)
}

func isMissingFolder(err error) bool {
	var pathErr *fs.PathError
	return errors.As(err, &pathErr) && pathErr.Op == "chdir" && errors.Is(err, fs.ErrNotExist)
}

type stderrCopy struct {
	pipe *os.File
	done chan struct{}
}

func startCopyingStderr(cmd *exec.Cmd, log io.Writer) (*stderrCopy, error) {
	pipe, processEnd, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("stderr pipe: %w", err)
	}
	cmd.Stderr = processEnd
	err = startWithReadableStderr(cmd, pipe)
	processEnd.Close() //nolint:errcheck // only the process writes to it
	if err != nil {
		pipe.Close() //nolint:errcheck // nothing was written to it
		return nil, err
	}
	stderr := &stderrCopy{pipe: pipe, done: make(chan struct{})}
	go func() {
		defer close(stderr.done)
		io.Copy(log, pipe) //nolint:errcheck // the process's logs are best effort
	}()
	return stderr, nil
}

type stdioPipes struct {
	stdin         io.WriteCloser
	stdout        *os.File
	processStdout *os.File
}

func cmdPipes(cmd *exec.Cmd) (stdioPipes, error) {
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return stdioPipes{}, fmt.Errorf("stdin pipe: %w", err)
	}
	// Not StdoutPipe: Wait closes that one as soon as the process exits, which loses text mini hasn't read yet.
	stdout, processStdout, err := os.Pipe()
	if err != nil {
		return stdioPipes{}, fmt.Errorf("stdout pipe: %w", err)
	}
	cmd.Stdout = processStdout
	return stdioPipes{stdin: stdin, stdout: stdout, processStdout: processStdout}, nil
}

type newStdioConnParams struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout io.ReadCloser
	logger *slog.Logger
}

func newConn(p newStdioConnParams) *StdioConnection {
	writeGate := make(chan struct{}, 1)
	writeGate <- struct{}{}
	return &StdioConnection{
		cmd:           p.cmd,
		stdin:         p.stdin,
		stdout:        p.stdout,
		stdoutDrained: make(chan struct{}),
		scanner:       NewScanner(p.stdout),
		pending:       newPendingMap(),
		done:          make(chan struct{}),
		logger:        p.logger,
		clock:         clock.System(),
		writeGate:     writeGate,
	}
}

func (c *StdioConnection) IsClosed() bool {
	select {
	case <-c.done:
		return true
	default:
		return false
	}
}

func (c *StdioConnection) Close() error {
	c.closeDone()
	if c.listenCancel != nil {
		c.listenCancel()
	}
	waitErr := c.shutdownProcess()
	if c.listenDone != nil {
		<-c.listenDone
	}
	return waitErr
}

func (c *StdioConnection) shutdownProcess() error {
	c.shutdownOnce.Do(func() { c.waitErr = c.endProcess() })
	return c.waitErr
}

const (
	closedStdinGrace   = 2 * time.Second
	sigtermGrace       = 3 * time.Second
	installFinishLimit = 5 * time.Minute
	oneShotFinishLimit = 5 * time.Second
	outputDrainLimit   = 500 * time.Millisecond
)

var errStillRunning = errors.New("it didn't exit when mini closed its stdin")

func (c *StdioConnection) endProcess() error {
	c.stdin.Close() //nolint:errcheck // waiting for the process below decides how it ended
	if c.cmd.Process == nil {
		return nil
	}
	exited := make(chan error, 1)
	go func() { exited <- c.awaitExit() }()
	select {
	case err := <-exited:
		return err
	case <-c.clock.After(closedStdinGrace):
	}
	c.cmd.Process.Signal(syscall.SIGTERM) //nolint:errcheck // Windows has no SIGTERM; killAfter ends it there
	if c.sawMCPMessage.Load() {
		return c.killAfter(sigtermGrace, exited)
	}
	// A silent npx may still be installing the server. A kill would leave a broken install that fails every later
	// start; SIGTERM makes npx undo it.
	if c.command.LongLived {
		go c.killAfter(installFinishLimit, exited) //nolint:errcheck // Close has returned, so nobody reads how it ended
	} else {
		c.killAfter(oneShotFinishLimit, exited) //nolint:errcheck // errStillRunning says more than how it was killed
	}
	return errStillRunning
}

func (c *StdioConnection) killAfter(limit time.Duration, exited <-chan error) error {
	select {
	case err := <-exited:
		return err
	case <-c.clock.After(limit):
		c.cmd.Process.Kill() //nolint:errcheck // an exited child may reject Kill; Wait observes its exit status.
		return <-exited
	}
}

func (c *StdioConnection) awaitExit() error {
	err := c.cmd.Wait()
	c.drainOutput()
	// Closing the pipes unblocks reads, but a reader stuck writing to mini's log can still outlive Close.
	c.stdout.Close()      //nolint:errcheck // it was only read
	c.stderr.pipe.Close() //nolint:errcheck // it was only read
	return err
}

func (c *StdioConnection) drainOutput() {
	// A child the server started (sh -c, npx) outlives a kill and holds its output open for as long as it runs.
	limit := c.clock.After(outputDrainLimit)
	for _, drained := range []chan struct{}{c.stdoutDrained, c.stderr.done} {
		select {
		case <-drained:
		case <-limit:
			return
		}
	}
}

func (c *StdioConnection) closeDone() {
	c.closeDoneOnce.Do(func() { close(c.done) })
}

func (c *StdioConnection) abandon() {
	c.closeDone()
	go c.shutdownProcess() //nolint:errcheck // the failed call must not wait for the server to exit; Close does
}

func describeEnd(waitErr error) string {
	switch {
	case errors.Is(waitErr, errStillRunning):
		return "closed its output but kept running"
	case waitErr == nil:
		return "exited (exit status 0)"
	}
	return fmt.Sprintf("exited (%s)", waitErr)
}
