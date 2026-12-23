package invoke

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"time"

	"github.com/getfusi/mini/internal/auth/provider"
	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/ops"
	"github.com/getfusi/mini/internal/registry"
	"github.com/getfusi/mini/internal/transport"
)

const defaultHandshakeTimeout = 30 * time.Second

type OpenParams struct {
	DialParams
	// Nil uses the system clock, independently of Clock.
	HandshakeClock clock.Clock
}

// Open dials the server and lists its tools within its handshake_timeout. A listing refused for a
// missing OAuth login records the requirement and returns an error wrapping
// transport.ErrReauthRequired.
func Open(ctx context.Context, op OpenParams) (transport.Connection, transport.ToolList, error) {
	p := op.withDefaults()
	openCtx, cancel, timeout := withHandshakeTimeout(ctx, op.HandshakeClock, p.Server.HandshakeTimeout)
	defer cancel()
	h := handshake{parent: ctx, timeout: timeout}
	conn, err := h.dial(openCtx, p)
	if err != nil {
		return nil, transport.ToolList{}, err
	}
	tools, err := conn.ListTools(openCtx)
	if err != nil {
		conn.Close() //nolint:errcheck // The listing error is what the caller needs.
		return nil, transport.ToolList{}, p.explainListFailure(ctx, h.explain(openCtx, p, err))
	}
	return conn, tools, nil
}

// ListToolsOrExplain lists a connected server's tools within its handshake_timeout, and fails with Open's messages.
func ListToolsOrExplain(ctx context.Context, conn transport.Connection, p DialParams) (transport.ToolList, error) {
	p = p.withDefaults()
	listCtx, cancel, timeout := withHandshakeTimeout(ctx, nil, p.Server.HandshakeTimeout)
	defer cancel()
	tools, err := conn.ListTools(listCtx)
	if err != nil {
		err = handshake{parent: ctx, timeout: timeout}.explain(listCtx, p, err)
		return transport.ToolList{}, p.explainListFailure(ctx, err)
	}
	return tools, nil
}

func (p DialParams) explainListFailure(ctx context.Context, err error) error {
	return p.plain(markOAuthIfRequired(ctx, p, fmt.Errorf("list tools from %s: %w", p.Server.Name, err)))
}

// DialWithinHandshake is Dial bounded by the server's handshake_timeout. Dial sends nothing to a URL server, so only a
// command server's handshake is bounded here; Ready bounds a URL server's.
func DialWithinHandshake(ctx context.Context, p DialParams) (transport.Connection, error) {
	p = p.withDefaults()
	dialCtx, cancel, timeout := withHandshakeTimeout(ctx, nil, p.Server.HandshakeTimeout)
	defer cancel()
	return handshake{parent: ctx, timeout: timeout}.dial(dialCtx, p)
}

// ListToolsWithinHandshake lists the connected server's tools within its handshake_timeout, so a server that stalls on
// tools/list cannot hang a caller that only wants to explain a failure.
func ListToolsWithinHandshake(
	ctx context.Context,
	conn transport.Connection,
	server config.ServerConfig,
) (transport.ToolList, error) {
	listCtx, cancel, _ := withHandshakeTimeout(ctx, nil, server.HandshakeTimeout)
	defer cancel()
	return conn.ListTools(listCtx)
}

type connector interface {
	Connect(ctx context.Context) error
}

// Ready makes a URL server's first exchange within handshake_timeout, because inside the first call it would run on
// tool_timeout and a server that never answers would read as a slow tool. A dialed command server is already ready.
func Ready(ctx context.Context, conn transport.Connection, p DialParams) error {
	c, ok := conn.(connector)
	if !ok {
		return nil
	}
	p = p.withDefaults()
	readyCtx, cancel, timeout := withHandshakeTimeout(ctx, nil, p.Server.HandshakeTimeout)
	defer cancel()
	if err := c.Connect(readyCtx); err != nil {
		explained := handshake{parent: ctx, timeout: timeout}.explain(readyCtx, p, err)
		return p.plain(fmt.Errorf("connect to %s: %w", p.Server.Name, explained))
	}
	return nil
}

type handshake struct {
	parent  context.Context
	timeout time.Duration
}

func (h handshake) dial(ctx context.Context, p DialParams) (transport.Connection, error) {
	conn, err := Dial(ctx, p)
	if err != nil {
		return nil, p.plain(fmt.Errorf("connect to %s: %w", p.Server.Name, h.explain(ctx, p, err)))
	}
	return conn, nil
}

// explain names the setting to raise; clock.WithTimeout also expires as Canceled, which would read as if the caller
// gave up.
func (h handshake) explain(ctx context.Context, p DialParams, err error) error {
	if h.parent.Err() == nil && ctx.Err() != nil {
		return handshakeTimeoutError(h.timeout, p, err)
	}
	return err
}

func handshakeTimeoutError(timeout time.Duration, p DialParams, err error) error {
	if errors.Is(err, transport.ErrNotMCPOutput) { // it exited before the deadline, so time didn't cause it
		return err
	}
	return &handshakeTimeoutErr{
		timeout:       timeout,
		file:          config.ServerPath(p.ConfigDir, p.Server.Name),
		runsCommand:   !p.Server.IsHTTPTransport(),
		printedNonMCP: errors.Is(err, transport.ErrPrintedNonMCP),
	}
}

type handshakeTimeoutErr struct {
	timeout       time.Duration
	file          string
	runsCommand   bool
	printedNonMCP bool
}

func (e *handshakeTimeoutErr) Error() string {
	if e.runsCommand && !e.printedNonMCP {
		return fmt.Sprintf(
			"it didn't start within handshake_timeout (%s). Run its command in a terminal to see why, "+
				"or raise handshake_timeout in %s",
			e.timeout, e.file,
		)
	}
	msg := fmt.Sprintf(
		"no reply within handshake_timeout (%s); raise handshake_timeout in %s to wait longer",
		e.timeout,
		e.file,
	)
	if e.printedNonMCP {
		msg += "; " + transport.ErrPrintedNonMCP.Error()
	}
	return msg
}

func (e *handshakeTimeoutErr) Unwrap() []error {
	if e.printedNonMCP {
		return []error{context.DeadlineExceeded, transport.ErrPrintedNonMCP}
	}
	return []error{context.DeadlineExceeded}
}

func (p DialParams) plain(err error) error {
	if errors.Is(err, transport.ErrTooManyTools) {
		return &PlainError{Msg: fmt.Sprintf("%s %s.", p.Server.Name, transport.ErrTooManyTools), Err: err}
	}
	explained := PlainConnectError(p.Server.URL, err)
	var plainErr *PlainError
	if errors.As(explained, &plainErr) {
		p.Logger.Debug("connect failed", "server", p.Server.Name, "error", transport.RedactedError(err).Error())
	}
	return explained
}

func (p DialParams) withDefaults() DialParams {
	if p.Clock == nil {
		p.Clock = clock.System()
	}
	if p.Logger == nil {
		p.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return p
}

func withHandshakeTimeout(
	ctx context.Context,
	c clock.Clock,
	spec string,
) (context.Context, context.CancelFunc, time.Duration) {
	d, bounded := handshakeTimeout(spec)
	if !bounded {
		return ctx, func() {}, 0
	}
	if c == nil {
		// Stdio's probe needs a real deadline to leave time for initialize.
		deadlineCtx, cancel := context.WithTimeout(ctx, d)
		return deadlineCtx, cancel, d
	}
	ctx, cancel := clock.WithTimeout(ctx, c, d)
	return ctx, cancel, d
}

func handshakeTimeout(spec string) (time.Duration, bool) {
	ts, err := config.ParseTimeoutSpec(spec, defaultHandshakeTimeout)
	if err != nil {
		slog.Warn("invalid handshake_timeout spec, using default", "spec", spec, "default", defaultHandshakeTimeout)
		return defaultHandshakeTimeout, true
	}
	return ts.Duration, ts.Enabled
}

func markOAuthIfRequired(ctx context.Context, p DialParams, connErr error) error {
	required, err := ops.DetectOAuth(
		ctx,
		ops.DetectOAuthParams{ConfigDir: p.ConfigDir, Server: p.Server, ConnErr: connErr},
	)
	if err != nil {
		p.Logger.Warn("persist discovered oauth requirement", "server", p.Server.Name, "err", err)
	}
	if needsToken := ops.AsNeedsTokenError(p.ConfigDir, p.Server, connErr); needsToken != nil {
		return needsToken
	}
	if !required {
		return connErr
	}
	return fmt.Errorf(
		"%s needs a login; run `mini login %s`: %w: %w",
		p.Server.Name, p.Server.Name, transport.ErrReauthRequired, connErr,
	)
}

type ProbeParams struct {
	Config    *config.Config
	ConfigDir string
	Server    config.ServerConfig
	// Nil gives the probe a registry of its own.
	ProviderRegistry *provider.Registry
}

// Probe opens the server as the daemon would, then closes it. It returns the number of tools an
// agent would see, so disabled and duplicate tools don't count.
func Probe(ctx context.Context, p ProbeParams) (int, error) {
	providers := p.ProviderRegistry
	if providers == nil {
		providers = provider.NewRegistry()
		defer providers.Close()
	}
	conn, tools, err := Open(ctx, OpenParams{DialParams: DialParams{
		Config: p.Config, Server: p.Server, ConfigDir: p.ConfigDir, ProviderRegistry: providers,
	}})
	if err != nil {
		return 0, err
	}
	conn.Close() //nolint:errcheck // Cleanup can't change the probe's answer.
	return enabledToolCount(p.Server, tools), nil
}

func enabledToolCount(sc config.ServerConfig, tools transport.ToolList) int {
	reg := registry.New()
	reg.AddServer(registry.ServerParams{
		Name: sc.Name, Defs: tools.Tools, Perm: sc.Permissions,
		AliasByToolName: config.AliasesFromProjections(sc.Projections),
	})
	return reg.ToolCount(sc.Name)
}

// ProbeServer is Probe with the main config loaded from configDir; it reports only whether the
// server connects.
func ProbeServer(ctx context.Context, configDir string, sc config.ServerConfig) error {
	cfg, err := config.LoadMain(configDir)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	_, err = Probe(ctx, ProbeParams{Config: cfg, ConfigDir: configDir, Server: sc})
	return err
}
