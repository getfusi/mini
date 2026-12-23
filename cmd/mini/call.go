package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/getfusi/mini/internal/auth/provider"
	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/invoke"
	"github.com/getfusi/mini/internal/projection"
	"github.com/getfusi/mini/internal/response"
	"github.com/getfusi/mini/internal/toolresult"
	"github.com/getfusi/mini/internal/transport"
)

const callLong = "PARAMS is a JSON object of tool arguments, or - to read it from stdin. `mini ls SERVER TOOL` lists a tool's arguments."

const callExample = `  mini call deepwiki read_wiki_structure '{"repoName": "facebook/react"}'
  echo '{"repoName": "facebook/react"}' | mini call deepwiki read_wiki_structure -`

func newCallCmd(opts *rootOptions) *cobra.Command {
	f := callFlags{}
	cmd := &cobra.Command{
		Use:     "call SERVER TOOL [PARAMS]",
		Short:   "Call a server's tool from the terminal (exits 1 if the tool fails)",
		Long:    callLong,
		Example: callExample,
		Args:    usageArgs(cobra.RangeArgs(2, 3)),
		PreRunE: func(*cobra.Command, []string) error { return f.validate() },
		RunE: func(cmd *cobra.Command, args []string) error {
			return runCallCmd(runCallParams{configDir: opts.configDir, args: args, flags: f})
		},
	}
	cmd.Flags().
		BoolVar(&f.direct, "direct", false, "connect from this terminal, with its environment, instead of through the running mini")
	addCallOutputFlags(cmd, &f)
	return cmd
}

func addCallOutputFlags(cmd *cobra.Command, f *callFlags) {
	cmd.Flags().SortFlags = false // alphabetical order would list --projection between the output formats
	cmd.Flags().BoolVarP(&f.json, "json", "j", false, "JSON output (projected envelope, default)")
	cmd.Flags().BoolVarP(&f.toon, "toon", "t", false, "TOON format (token-oriented object notation)")
	cmd.Flags().BoolVarP(&f.raw, "raw", "r", false, "raw upstream response, no projection")
	cmd.Flags().StringVar(&f.tryProjection, "projection", "",
		"try this projection (JSON) on this call instead of the saved one; saves nothing")
}

type callOutput int

const (
	callOutputJSON callOutput = iota
	callOutputToon
	callOutputRaw
)

type callFlags struct {
	direct        bool
	json          bool
	toon          bool
	raw           bool
	tryProjection string
}

type runCallParams struct {
	configDir string
	args      []string
	flags     callFlags
}

type executeProjectedParams struct {
	ctx  context.Context
	conn transport.Connection
	call callContext
	mode callOutput
}

func (f callFlags) validate() error {
	if f.enabledCount() > 1 {
		return usageErrf("choose only one output mode: --json, --toon, or --raw")
	}
	if f.raw && f.tryProjection != "" {
		return usageErrf("--projection can't be combined with -r, which skips projection; drop one")
	}
	return nil
}

func (f callFlags) enabledCount() int {
	count := 0
	for _, enabled := range []bool{f.json, f.toon, f.raw} {
		if enabled {
			count++
		}
	}
	return count
}

// rpcInvalidParams is what most servers answer for an unknown tool name, and for bad arguments.
const rpcInvalidParams = -32602

type callContext struct {
	cfg        *config.Config
	sc         *config.ServerConfig
	configDir  string
	serverName string
	toolName   string
	params     map[string]any
	clock      clock.Clock
	flags      callFlags
	rule       *config.ProjectionConfig
}

func runCallCmd(p runCallParams) error {
	cc, err := parseCallContext(p.configDir, p.args)
	if err != nil {
		return &exitError{code: 2, err: err}
	}
	cc.clock, cc.flags = clock.System(), p.flags
	if cc.rule, err = parseCandidateRule(p.flags.tryProjection); err != nil {
		return &exitError{code: 2, err: err}
	}
	if !cc.sc.Permissions.Enables(cc.toolName) {
		return fmt.Errorf("tool not found: %s", cc.toolName)
	}
	ctx, cancel := shutdownContext(signal.NotifyContext)
	defer cancel()
	conn, err := dialCall(ctx, cc, newProviderRegistry(ctx))
	if err != nil {
		return &exitError{code: 2, err: err}
	}
	defer conn.Close() //nolint:errcheck // The call result is authoritative; closing a killed stdio process may report its exit status.
	return callTool(ctx, conn, cc)
}

func callTool(ctx context.Context, conn transport.Connection, cc callContext) error {
	if err := invoke.Ready(ctx, conn, cc.dialParams(nil)); err != nil {
		return cc.explainLogin(err)
	}
	projFormat := config.ProjectionFormat(cc.toolRule())
	mode := resolveCallOutput(cc.flags, projFormat, cc.cfg.ResponseFormat)
	if mode == callOutputRaw {
		return executeRaw(ctx, conn, cc)
	}
	return executeProjected(executeProjectedParams{ctx: ctx, conn: conn, call: cc, mode: mode})
}

func parseCallContext(configDir string, args []string) (callContext, error) {
	params, err := parseParams(args)
	if err != nil {
		return callContext{}, err
	}
	serverName, toolName := args[0], args[1]
	cfg, sc, err := loadOneServer(configDir, serverName, os.Stderr)
	if err != nil {
		return callContext{}, err
	}
	return callContext{
		cfg:        cfg,
		sc:         sc,
		configDir:  configDir,
		serverName: serverName,
		toolName:   toolName,
		params:     params,
	}, nil
}

func (cc callContext) toolRule() *config.ProjectionConfig {
	if cc.rule != nil {
		return cc.rule
	}
	return config.ProjectionForTool(cc.sc.Projections, cc.toolName)
}

func parseCandidateRule(raw string) (*config.ProjectionConfig, error) {
	if raw == "" {
		return nil, nil
	}
	rule, err := decodeCandidateRule(raw)
	if isRuleShapeError(err) {
		return nil, fmt.Errorf("--projection must be one JSON object such as '{\"exclude\": [\"body\"]}': %w", err)
	}
	if err != nil {
		return nil, fmt.Errorf("--projection: %w", err)
	}
	if rule.Alias != "" {
		return nil, errors.New("--projection can't try an alias, which renames the tool for agents; remove alias")
	}
	if err := config.ValidateProjection(&rule); err != nil {
		return nil, fmt.Errorf("--projection: %w", err)
	}
	return &rule, nil
}

var (
	errTextAfterRule = errors.New("text after the object")
	errRuleNotObject = errors.New("not an object")
)

func isRuleShapeError(err error) bool {
	var syntax *json.SyntaxError
	var wrongType *json.UnmarshalTypeError
	return errors.As(err, &syntax) || errors.As(err, &wrongType) ||
		errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, errTextAfterRule) || errors.Is(err, errRuleNotObject)
}

func decodeCandidateRule(raw string) (config.ProjectionConfig, error) {
	var rule config.ProjectionConfig
	if !strings.HasPrefix(strings.TrimSpace(raw), "{") {
		return rule, errRuleNotObject
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	if err := dec.Decode(&rule); err != nil {
		return rule, err
	}
	if err := dec.Decode(new(json.RawMessage)); !errors.Is(err, io.EOF) {
		return rule, errTextAfterRule
	}
	return rule, nil
}

func (cc callContext) dialParams(providers *provider.Registry) invoke.DialParams {
	return invoke.DialParams{
		Logger: textLogger(os.Stderr, slog.LevelError), Config: cc.cfg, Server: *cc.sc, Clock: cc.clock,
		ConfigDir: cc.configDir, ProviderRegistry: providers,
	}
}

func dialCall(ctx context.Context, cc callContext, providers *provider.Registry) (transport.Connection, error) {
	conn, _, err := openCommandConnection(ctx, daemonConnectParams{
		configDir: cc.configDir, cfg: cc.cfg,
		sc: *cc.sc, prepare: true, direct: cc.flags.direct,
	}, cc.dialParams(providers))
	return conn, cc.explainLogin(err)
}

func (cc callContext) explainLogin(err error) error {
	return cmp.Or(invoke.LoginRemedy(invoke.LoginRemedyParams{ConfigDir: cc.configDir, Server: *cc.sc}, err), err)
}

func executeRaw(ctx context.Context, conn transport.Connection, cc callContext) error {
	raw, err := invoke.InvokeRaw(
		ctx,
		invoke.InvokeRawParams{
			Conn: conn, Server: *cc.sc, ConfigDir: cc.configDir, Tool: cc.toolName, Params: cc.params,
		},
	)
	if err != nil {
		return cc.explainLogin(err)
	}
	fmt.Println(string(raw))
	return nil
}

func executeProjected(p executeProjectedParams) error {
	store, err := openCallStore(p.call.cfg, p.call.configDir, p.call.clock)
	if err != nil {
		return err
	}
	defer store.Close()

	env, err := invoke.Invoke(p.ctx, buildInvokeParams(p.conn, p.call, store))
	if errors.Is(err, invoke.ErrToolReturnedError) {
		hintToolError(p.ctx, p.conn, p.call)
	} else if isInvalidParams(err) {
		hintRejectedTool(p.ctx, p.conn, p.call)
	}
	if err != nil {
		return p.call.explainLogin(err)
	}
	return printCallOutput(env, p.mode)
}

func openCallStore(cfg *config.Config, configDir string, clock clock.Clock) (*response.Store, error) {
	logger := textLogger(os.Stderr, slog.LevelError)
	return newCallStore(callStoreParams{
		Config:    cfg,
		ConfigDir: configDir,
		Logger:    logger,
		Clock:     clock,
	})
}

func buildInvokeParams(conn transport.Connection, cc callContext, store *response.Store) invoke.InvokeParams {
	return invoke.InvokeParams{
		Server:    *cc.sc,
		ConfigDir: cc.configDir,
		Tool:      cc.toolName,
		Params:    cc.params,
		Conn:      conn,
		ProjCfg:   cc.toolRule(),
		ProjDefs:  projection.DefaultsFrom(cc.cfg),
		Builder:   response.NewBuilder(store),
	}
}

// hintToolError runs only after a failed call, so listing tools here adds no round trip to a successful one.
func hintToolError(ctx context.Context, conn transport.Connection, cc callContext) {
	if toolMissing(ctx, conn, cc) {
		printNoTool(cc)
		return
	}
	hintArguments(cc)
}

// hintRejectedTool covers servers that answer an unknown tool with a protocol error instead of an isError result.
func hintRejectedTool(ctx context.Context, conn transport.Connection, cc callContext) {
	if toolMissing(ctx, conn, cc) {
		printNoTool(cc)
	}
}

func isInvalidParams(err error) bool {
	var rpcErr *transport.RPCError
	return errors.As(err, &rpcErr) && rpcErr.Code == rpcInvalidParams
}

func toolMissing(ctx context.Context, conn transport.Connection, cc callContext) bool {
	tools, err := invoke.ListToolsWithinHandshake(ctx, conn, *cc.sc)
	return err == nil && !hasToolNamed(tools.Tools, cc.toolName)
}

func printNoTool(cc callContext) {
	printNotice(
		os.Stderr,
		"mini: %s has no tool %s; `mini ls %s` lists its tools\n",
		cc.serverName,
		cc.toolName,
		cc.serverName,
	)
}

func hasToolNamed(tools []transport.ToolDefinition, name string) bool {
	return slices.ContainsFunc(tools, func(t transport.ToolDefinition) bool { return t.Name == name })
}

func hintArguments(cc callContext) {
	if len(cc.params) == 0 {
		printNotice(
			os.Stderr,
			"mini: %s may need arguments; `mini ls %s %s` lists them\n",
			cc.toolName,
			cc.serverName,
			cc.toolName,
		)
	}
}

func parseParams(pos []string) (map[string]any, error) {
	if len(pos) < 3 {
		return map[string]any{}, nil
	}
	raw, err := readParamBytes(pos[2])
	if err != nil {
		return nil, fmt.Errorf("read stdin: %w", err)
	}
	var params map[string]any
	if err := json.Unmarshal(raw, &params); err != nil {
		return nil, fmt.Errorf("PARAMS must be a JSON object such as '{\"name\": \"value\"}': %w", err)
	}
	exact, _ := toolresult.DecodeExactJSON(raw)
	params, _ = exact.(map[string]any)
	return params, nil
}

func readParamBytes(arg string) ([]byte, error) {
	if arg != "-" {
		return []byte(arg), nil
	}
	return io.ReadAll(os.Stdin)
}

func resolveCallOutput(f callFlags, projFormat, cfgFormat config.ResponseFormat) callOutput {
	if f.raw {
		return callOutputRaw
	}
	var explicit config.ResponseFormat
	if f.toon {
		explicit = config.FormatToon
	} else if f.json {
		explicit = config.FormatJSON
	}
	if config.EffectiveFormat(explicit, projFormat, cfgFormat) == config.FormatToon {
		return callOutputToon
	}
	return callOutputJSON
}

func printCallOutput(env *response.Envelope, mode callOutput) error {
	if mode == callOutputToon {
		text, err := env.Toon()
		if err != nil {
			return fmt.Errorf("encode TOON response: %w", err)
		}
		fmt.Println(text)
		return nil
	}
	b, err := json.MarshalIndent(env, "", "  ")
	if err != nil {
		return fmt.Errorf("encode JSON response: %w", err)
	}
	fmt.Println(string(b))
	return nil
}
