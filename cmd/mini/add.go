package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"strings"
	"time"
	"unicode"

	"github.com/spf13/cobra"

	"github.com/getfusi/mini/internal/agents"
	"github.com/getfusi/mini/internal/auth"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/invoke"
	"github.com/getfusi/mini/internal/ops"
	"github.com/getfusi/mini/internal/termtext"
	"github.com/getfusi/mini/internal/transport"
)

const addProbeTimeout = 15 * time.Second

type stringSlice []string

func (s *stringSlice) String() string     { return strings.Join(*s, ", ") }
func (s *stringSlice) Set(v string) error { *s = append(*s, v); return nil }
func (s *stringSlice) Type() string       { return "string" }

const addLongHelp = `Add a server by its URL with --url, or by the command that starts it after --,
which passes every argument to the command unchanged. One --from-* flag imports
another app's servers instead.`

const addExamples = `  mini add api --url https://example.com/mcp
  mini add local -- npx -y server-package`

func newAddCmd(opts *rootOptions) *cobra.Command {
	sf := serverFlags{}
	imports := importFlags{}
	cmd := &cobra.Command{
		Use:     "add NAME (--url URL | -- CMD [ARGS...])",
		Short:   "Add a server",
		Long:    addLongHelp,
		Example: addExamples,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runAddParsed(addParams{
				configDir: opts.configDir,
				args:      args,
				dash:      cmd.ArgsLenAtDash(),
				server:    sf,
				imports:   imports,
				out:       cmd.OutOrStdout(),
				errOut:    cmd.ErrOrStderr(),
			})
		},
	}
	bindAddFlags(cmd, &sf, &imports)
	return cmd
}

func bindAddFlags(cmd *cobra.Command, sf *serverFlags, imports *importFlags) {
	flags := cmd.Flags()
	flags.StringVar(&sf.url, "url", "", "HTTP/SSE server URL")
	flags.Var(&sf.headers, "header", "HTTP header as Key=Value (repeatable)")
	flags.BoolVar(&sf.noConnect, "no-connect", false, "skip connectivity check and OAuth authorization")
	flags.StringVar(&imports.claude, "from-claude", "", "import from Claude Desktop / Claude Code config JSON")
	flags.StringVar(&imports.cursor, "from-cursor", "", "import from Cursor mcp.json config")
	flags.StringVar(&imports.codex, "from-codex", "", "import from Codex config.toml")
	flags.StringVar(&imports.openclaw, "from-openclaw", "", "import from OpenClaw (MoltBot) openclaw.json config")
}

func newRmCmd(opts *rootOptions) *cobra.Command {
	return &cobra.Command{
		Use:     "rm NAME",
		Aliases: []string{"remove"},
		Short:   "Remove a server",
		Args:    usageArgs(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runRemove(opts.configDir, args, cmd.OutOrStdout())
		},
	}
}

type addParams struct {
	configDir string
	args      []string
	dash      int
	server    serverFlags
	imports   importFlags
	out       io.Writer
	errOut    io.Writer
}

func runAddParsed(p addParams) error {
	if handled, err := runAddImport(p); handled {
		return err
	}
	return runAddServer(p)
}

func runAddImport(p addParams) (bool, error) {
	if importCount(p.imports) > 0 {
		if importCount(p.imports) != 1 || len(p.args) != 0 || p.dash >= 0 || p.server.hasServerOptions() {
			return true, usageErrf("import mode accepts exactly one --from-* flag and no server arguments")
		}
		return true, importFromFlag(p)
	}
	return false, nil
}

func runAddServer(p addParams) error {
	if len(p.args) == 0 {
		return usageErrf(
			"give the server a name and its URL, as in `mini add NAME --url URL`, or the command that starts it, as in `mini add NAME -- CMD [ARGS...]`",
		)
	}
	p.server.name = p.args[0]
	if p.server.url != "" {
		if p.dash >= 0 || len(p.args) != 1 {
			return usageErrf("give a server either --url or a command after --, not both")
		}
		if err := checkServerURL(p.server.url); err != nil {
			return err
		}
		if err := checkHeaderFlags(p.server.headers); err != nil {
			return err
		}
		return addNamedServer(p.configDir, p.server, p.out)
	}
	if p.dash != 1 || len(p.args) < 2 {
		return usageErrf(
			"give the server's URL with --url, or the command that starts it after --, as in `mini add NAME -- CMD [ARGS...]`",
		)
	}
	p.server.cmdArgs = p.args[1:]
	return addNamedServer(p.configDir, p.server, p.out)
}

type importFlags struct {
	claude, cursor, codex, openclaw string
}

func importCount(f importFlags) int {
	count := 0
	for _, path := range []string{f.claude, f.cursor, f.codex, f.openclaw} {
		if path != "" {
			count++
		}
	}
	return count
}

type serverFlags struct {
	name, url string
	headers   stringSlice
	cmdArgs   []string
	noConnect bool
}

func (f serverFlags) hasServerOptions() bool {
	return f.url != "" || len(f.headers) > 0 || f.noConnect
}

type importSource struct {
	path string
	read func(path string) (map[string]agents.Server, error)
	tip  string
}

const (
	headersTip = "tip: replace any literal tokens in headers with ${ENV_VAR} references"
	envTip     = "tip: replace any literal tokens in env with ${ENV_VAR} references"
)

func selectedImport(f importFlags) importSource {
	switch {
	case f.claude != "":
		return importSource{path: f.claude, read: agents.ReadClaude, tip: headersTip}
	case f.cursor != "":
		return importSource{path: f.cursor, read: agents.ReadClaude, tip: headersTip}
	case f.codex != "":
		return importSource{path: f.codex, read: agents.ReadCodex, tip: envTip}
	default:
		return importSource{path: f.openclaw, read: agents.ReadOpenClaw, tip: envTip}
	}
}

func importFromFlag(p addParams) error {
	src := selectedImport(p.imports)
	servers, err := src.read(src.path)
	if err != nil {
		return err
	}
	if len(servers) == 0 {
		printNotice(p.out, "no MCP servers found in %s\n", src.path)
		return nil
	}
	imp := serverImport{configDir: p.configDir, source: src.path, out: p.out, errOut: p.errOut}
	added, failed := imp.addAll(servers)
	if len(added) > 0 {
		printNotice(p.out, "%s\n", src.tip)
	}
	if failed > 0 {
		return fmt.Errorf("%d of %d servers in %s could not be added", failed, len(servers), src.path)
	}
	return nil
}

func addNamedServer(configDir string, sf serverFlags, out io.Writer) error {
	if sf.url == "" && len(sf.cmdArgs) == 0 {
		return usageErrf("provide --url or a command after NAME")
	}
	sc := sf.serverConfig()
	if refuseMiniItself(sc) {
		return errors.New("that command runs mini itself; mini can't be one of its own servers")
	}
	added, err := ops.AddServer(configDir, sc)
	if err != nil {
		return err
	}
	printAdded(out, added)
	if warning := unsetEnvWarning(added.Config, added.Path); warning != "" {
		printNotice(out, "warning: %s\n", warning)
	}
	if sf.url != "" && !sf.noConnect {
		connectAndAuthorizeIfNeeded(configDir, sf.name, out)
	}
	return nil
}

func refuseMiniItself(sc config.ServerConfig) bool {
	selfPath, _ := os.Executable() //nolint:errcheck // without it, only the command's name identifies mini
	return agents.IsMiniEntry(sc, selfPath)
}

// unsetEnvWarning only knows this terminal's environment. A running mini read the shell profile when it
// started, for the names missing then, so a variable only the profile sets needs a restart either way.
func unsetEnvWarning(sc config.ServerConfig, file string) string {
	var unset *config.UnsetEnvError
	if !errors.As(config.UnsetEnvRefs(sc), &unset) {
		return ""
	}
	verb, pronoun := "isn't", "it's"
	if len(unset.Names) > 1 {
		verb, pronoun = "aren't", "they're"
	}
	return fmt.Sprintf(
		"%s: %s %s set in this terminal. If %s in your shell profile, run `mini daemon restart`, since mini reads "+
			"the profile only when it starts; otherwise, %s",
		unset.Field, strings.Join(unset.Names, ", "), verb, pronoun, config.UnsetEnvRemedy(unset.Names, file))
}

func (f serverFlags) serverConfig() config.ServerConfig {
	sc := config.ServerConfig{Name: f.name}
	if f.url != "" {
		sc.Transport = "http"
		sc.URL = f.url
		sc.Headers = parseHeaders(f.headers)
		return sc
	}
	sc.Command = f.cmdArgs[0]
	sc.Args = f.cmdArgs[1:]
	return sc
}

func runRemove(configDir string, args []string, out io.Writer) error {
	if len(args) != 1 {
		return usageErrf("usage: mini rm NAME")
	}
	name := args[0]
	if err := ops.RemoveServer(configDir, name); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return unknownServer(name)
		}
		return err
	}
	printNotice(out, "removed %s\n", name)
	return nil
}

func parseHeaders(pairs []string) map[string]string {
	out := make(map[string]string, len(pairs))
	for _, p := range pairs {
		k, v, _ := strings.Cut(p, "=")
		out[strings.TrimSpace(k)] = strings.TrimSpace(v)
	}
	return out
}

func connectAndAuthorizeIfNeeded(configDir, name string, out io.Writer) {
	scp, err := loadServerConfigForAdd(configDir, name)
	if err != nil {
		printNotice(out, "warning: could not reload config to check for required auth: %v\n", err)
		return
	}
	if scp == nil {
		return
	}
	if scp.ProjectionsErr != nil {
		warnUnprojected(out, *scp.ProjectionsErr)
	}
	if !scp.IsHTTPTransport() {
		return
	}
	sc := *scp
	if ops.MayNeedOAuth(sc) {
		sc = probeAndReport(configDir, sc, out)
	}
	if !sc.UsesOAuthLogin() {
		return
	}
	authorizeServer(authorizeParams{configDir: configDir, name: name, sc: sc, out: out})
}

func loadServerConfigForAdd(configDir, name string) (*config.ServerConfig, error) {
	sc, err := config.LoadServer(configDir, name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &sc, nil
}

type probedServer struct {
	server     config.ServerConfig
	connectErr error
}

// probeAndReload connects to sc once and rereads its file, which then carries any OAuth login the probe found.
func probeAndReload(ctx context.Context, configDir string, sc config.ServerConfig) (probedServer, error) {
	ctx, cancel := context.WithTimeout(ctx, addProbeTimeout)
	defer cancel()
	connectErr := invoke.ProbeServer(ctx, configDir, sc)
	reloaded, err := config.LoadServer(configDir, sc.Name)
	if err != nil {
		return probedServer{}, err
	}
	return probedServer{server: reloaded, connectErr: connectErr}, nil
}

func probeAndReport(configDir string, sc config.ServerConfig, out io.Writer) config.ServerConfig {
	probed, err := probeAndReload(context.Background(), configDir, sc)
	if err != nil {
		return sc
	}
	switch {
	case probed.connectErr == nil:
		printNotice(out, "connected to %s\n", sc.Name)
	case probed.server.UsesOAuthLogin():
		// authorizeServer reports this next; "could not connect" would mislead.
	default:
		printNotice(
			out,
			"note: couldn't connect to %s yet. %s\nmini keeps it and retries; `mini status` checks it again.\n",
			sc.Name,
			termtext.Safe(probed.connectErr.Error()),
		)
	}
	return probed.server
}

type authorizeParams struct {
	configDir string
	name      string
	sc        config.ServerConfig
	out       io.Writer
}

func authorizeServer(p authorizeParams) {
	cfg, err := config.LoadMain(p.configDir)
	if err != nil {
		printNotice(p.out, "warning: reload config for auth: %v\n", err)
		return
	}
	printNotice(p.out, "%s requires OAuth authorization\n", p.name)
	err = logIn(logInParams{
		configDir: p.configDir, cfg: cfg, sc: &p.sc, out: p.out, locateDaemon: daemonLocatorFor(p.configDir),
	})
	if err != nil {
		printAuthorizationFailure(p.out, p.name, err)
	}
}

func printAuthorizationFailure(out io.Writer, name string, err error) {
	explained := auth.ExplainLogin(name, err)
	if !strings.Contains(explained, "mini auth "+name) {
		explained += "\nTo sign in again, run:\n  mini auth " + name
	}
	printNotice(out, "note: automatic authorization failed:\n  %s\n", strings.ReplaceAll(explained, "\n", "\n  "))
}

func checkHeaderFlags(pairs []string) error {
	for _, pair := range pairs {
		if err := checkHeaderFlag(pair); err != nil {
			return err
		}
	}
	return nil
}

// checkHeaderFlag never echoes the value: a header usually holds a token.
func checkHeaderFlag(pair string) error {
	name, _, hasValue := strings.Cut(pair, "=")
	name = strings.TrimSpace(name)
	if hasValue && validHeaderName(name) {
		return nil
	}
	// "Name: value" is how curl and HTTP itself write a header. Any other shape may be a bare token.
	if before, _, colon := strings.Cut(name, ":"); colon && looksLikeHeaderName(strings.TrimSpace(before)) {
		return usageErrf("--header takes NAME=VALUE; write it as --header '%s=VALUE'", strings.TrimSpace(before))
	}
	return usageErrf("--header takes NAME=VALUE, as in --header 'Authorization=Bearer TOKEN'")
}

// looksLikeHeaderName keeps the user half of a 'user:password' credential out of the refusal: only a
// name headers commonly have is echoed back.
func looksLikeHeaderName(name string) bool {
	if !validHeaderName(name) {
		return false
	}
	return strings.EqualFold(name, "Authorization") || strings.EqualFold(name, "Cookie") ||
		(len(name) > 2 && strings.EqualFold(name[:2], "X-"))
}

// validHeaderName is RFC 9110's token, the only header name net/http will send.
func validHeaderName(name string) bool {
	return name != "" && !strings.ContainsFunc(name, func(r rune) bool { return !isTokenChar(r) })
}

func isTokenChar(r rune) bool {
	return r <= unicode.MaxASCII &&
		(unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("!#$%&'*+-.^_`|~", r))
}

// The transport would only fail on the first call, so a mistyped scheme is caught before it is saved.
func checkServerURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return fmt.Errorf(
			"%s isn't a web address: a server's URL starts with https:// or http://",
			termtext.Safe(transport.DisplayURL(raw)),
		)
	}
	return nil
}
