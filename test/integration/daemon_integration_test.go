//go:build integration

package integration_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/getfusi/mini/internal/daemon"
	"github.com/getfusi/mini/internal/testutil"
)

func shortConfigDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "mini")
	if err != nil {
		t.Fatalf("mkdir temp: %v", err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) }) //nolint:errcheck
	return dir
}

func socketPath(cfg string) string { return daemon.SocketPath(cfg) }

func daemonHTTPClient(cfg string) *http.Client {
	sock := socketPath(cfg)
	return &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", sock)
		},
	}}
}

func daemonHealthy(cfg string) bool {
	client := daemonHTTPClient(cfg)
	client.Timeout = 3 * time.Second
	resp, err := client.Get("http://localhost/healthz")
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// Generous for a loaded runner yet under stuckInitialize's 30s hold, so a /healthz that waits on upstreams fails.
const daemonHealthyBound = 20 * time.Second

func waitForDaemon(t *testing.T, cfg string) {
	t.Helper()
	deadline := time.Now().Add(daemonHealthyBound)
	for time.Now().Before(deadline) {
		if daemonHealthy(cfg) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("daemon did not become healthy within %v", daemonHealthyBound)
}

// /healthz answers before the upstreams connect, and a call in that window is told the server is
// still starting, so tests that call tools wait for every configured server first.
func startDaemon(t *testing.T, cfg string) *exec.Cmd {
	t.Helper()
	cmd := startHealthyDaemon(t, cfg)
	waitForDaemonServersConnected(t, cfg)
	return cmd
}

func startHealthyDaemon(t *testing.T, cfg string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(miniBin, "--config", cfg, "daemon")
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	stopDaemonsAtCleanup(t, cfg)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stopDaemonProcess(cmd) })
	waitForDaemon(t, cfg)
	return cmd
}

type killDaemonParams struct {
	Command   *exec.Cmd
	ConfigDir string
	Signal    syscall.Signal
}

func killDaemonProc(t *testing.T, p killDaemonParams) {
	t.Helper()
	if err := p.Command.Process.Signal(p.Signal); err != nil {
		t.Fatalf("signal daemon: %v", err)
	}
	p.Command.Wait() //nolint:errcheck
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if !daemonHealthy(p.ConfigDir) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("daemon still healthy after %v", p.Signal)
}

func readDaemonToken(t *testing.T, cfg string) string {
	t.Helper()
	data := testutil.ReadFile(t, filepath.Join(cfg, "internal", "daemon", "daemon.token"))
	return strings.TrimSpace(string(data))
}

func daemonForTest(t *testing.T) string {
	t.Helper()
	dir := mockFixtureDir(t, map[string]string{"get_item": `{"id":1,"name":"test"}`})
	cfg := shortConfigDir(t)
	writeFakeServer(t, cfg, fakeServerParams{ServerName: "svc", Fixtures: dir})
	return cfg
}

func startProxyCmd(t *testing.T, cfg string) (io.WriteCloser, *bufio.Scanner) {
	t.Helper()
	return startProxyCmdIn(t, cfg, "")
}

func startProxyCmdIn(t *testing.T, cfg, folder string) (io.WriteCloser, *bufio.Scanner) {
	t.Helper()
	args := []string{"--config", cfg, "connect", "--log-level", "error"}
	stopDaemonsAtCleanup(t, cfg)
	cmd := exec.Command(miniBin, args...)
	cmd.Dir = folder
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		stdin.Close()      //nolint:errcheck
		cmd.Process.Kill() //nolint:errcheck
		cmd.Wait()         //nolint:errcheck
	})
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 4<<20), 4<<20)
	return stdin, scanner
}

func connect(t *testing.T, cfg string) *mcpClient {
	t.Helper()
	return connectIn(t, cfg, "")
}

func connectIn(t *testing.T, cfg, folder string) *mcpClient {
	t.Helper()
	stdin, scanner := startProxyCmdIn(t, cfg, folder)
	c := newMCPClient(t, stdin, scanner)
	c.mustCall("initialize", map[string]any{
		"protocolVersion": "2024-11-05",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "test", "version": "0"},
	})
	return c
}

func connectProxy(t *testing.T, cfg string) *mcpClient { return connect(t, cfg) }

func TestIntegrationDaemon_basicToolCall(t *testing.T) {
	t.Parallel()
	cfg := daemonForTest(t)
	startDaemon(t, cfg)
	client := connectProxy(t, cfg)
	if e := client.execResult("svc", "get_item", nil); e.IsError {
		t.Errorf("expected ok=true, got: %+v", e)
	}
}

func TestIntegrationDaemon_spawnsOnDemandAndReuses(t *testing.T) {
	t.Parallel()
	cfg := daemonForTest(t)

	c1 := connectProxy(t, cfg)
	c1.mustCall("tools/list", map[string]any{})
	if !daemonHealthy(cfg) {
		t.Fatal("first connect did not spawn a daemon")
	}
	c2 := connectProxy(t, cfg)
	c2.mustCall("tools/list", map[string]any{})
	if got := len(daemonPIDs(cfg)); got != 1 {
		t.Errorf("expected exactly 1 daemon shared by two proxies, got %d", got)
	}
}

func TestIntegrationDaemon_sessionIsolation(t *testing.T) {
	t.Parallel()
	dir := mockFixtureDir(t, map[string]string{"get_item": `{"id":1,"secret":"x","name":"test"}`})
	cfg := shortConfigDir(t)
	writeFakeServer(t, cfg, fakeServerParams{ServerName: "svc", Fixtures: dir})

	startDaemon(t, cfg)
	c1 := connectProxy(t, cfg)
	c2 := connectProxy(t, cfg)

	c1.setProjection(setProjectionParams{
		Server:      "svc",
		Tool:        "get_item",
		Projection:  map[string]any{"exclude": []string{"secret"}},
		SessionOnly: true,
	})

	b1, _ := json.Marshal(c1.execResult("svc", "get_item", nil).Data)
	if strings.Contains(string(b1), "secret") {
		t.Errorf("c1: session projection should exclude secret, got: %s", b1)
	}
	b2, _ := json.Marshal(c2.execResult("svc", "get_item", nil).Data)
	if !strings.Contains(string(b2), "secret") {
		t.Errorf("c2: different session should still have secret, got: %s", b2)
	}
}

func TestIntegrationDaemon_noDaemonFlagStartsNoDaemon(t *testing.T) {
	t.Parallel()
	dir := mockFixtureDir(t, map[string]string{"ping": `{"ok":true}`})
	cfg := shortConfigDir(t)
	writeFakeServer(t, cfg, fakeServerParams{ServerName: "svc", Fixtures: dir})

	client := startServer(t, cfg)
	if e := client.execResult("svc", "ping", nil); e.IsError {
		t.Errorf("ping = %+v, want the server's answer", e)
	}
	if _, err := os.Stat(daemon.SocketPath(cfg)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("stat the daemon's socket = %v, want no daemon started", err)
	}
}

func TestIntegrationDaemon_tooLongConfigPathSaysWhyItServesOnItsOwn(t *testing.T) {
	t.Parallel()
	cfg := filepath.Join(t.TempDir(), strings.Repeat("c", 100))
	if err := os.MkdirAll(cfg, 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(miniBin, "--config", cfg, "connect")
	cmd.Stdin = strings.NewReader("")

	out, err := cmd.CombinedOutput()

	if err != nil || !strings.Contains(string(out), "mini's socket path is too long") ||
		!strings.Contains(string(out), "serving this agent on its own") {
		t.Errorf("mini connect = %v, output %q; want it to say why it serves on its own", err, out)
	}
}

// /healthz keys on HTTP server readiness, not upstream connectivity.
func TestIntegrationDaemon_healthyBeforeSlowUpstreamConnects(t *testing.T) {
	t.Parallel()
	cfg := shortConfigDir(t)
	writeFaultServer(t, faultServerParams{
		ConfigDir: cfg, ServerName: "slow", Fixtures: mockFixtureDir(t, map[string]string{"get_item": `{"id":1}`}),
		FaultJSON: stuckInitialize, HandshakeTimeout: "60s",
	})

	startHealthyDaemon(t, cfg)

	stdout, _, _ := runCLI(t, cfg, "status")
	if line := statusLine(stdout, "slow"); !strings.Contains(line, "connecting") {
		t.Errorf("status once the daemon is healthy = %q, want slow still connecting", line)
	}
}

func TestIntegrationDaemon_coldStartFirstToolsListIncludesASlowServer(t *testing.T) {
	t.Parallel()
	cfg := shortConfigDir(t)
	dir := mockFixtureDir(t, map[string]string{"get_item": `{"id":1}`})
	fault := map[string]any{"method": "initialize", "type": "slow_initialize", "delay_ms": 1500}
	faultJSON, _ := json.Marshal(fault) //nolint:errcheck // a map of strings and ints always encodes
	writeFaultServer(
		t,
		faultServerParams{ConfigDir: cfg, ServerName: "slow", Fixtures: dir, FaultJSON: string(faultJSON)},
	)

	raw := connectProxy(t, cfg).mustCall("tools/list", map[string]any{})

	if !strings.Contains(string(raw), "slow__get_item") {
		t.Errorf("first tools/list on a cold start = %s, want the slow server's tools", raw)
	}
}

func TestIntegrationDaemon_healthzEndpoint(t *testing.T) {
	t.Parallel()
	cfg := shortConfigDir(t)
	startDaemon(t, cfg)

	resp, err := daemonHTTPClient(cfg).Get("http://localhost/healthz")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
	var body map[string]any
	json.NewDecoder(resp.Body).Decode(&body) //nolint:errcheck
	if body["ok"] != true {
		t.Errorf("healthz should return ok=true, got: %v", body)
	}
}

func TestIntegrationDaemon_proxyModeToolCall(t *testing.T) {
	t.Parallel()
	cfg := daemonForTest(t)
	startDaemon(t, cfg)
	client := connectProxy(t, cfg)
	raw := client.mustCall("tools/call", map[string]any{
		"name":      "svc__get_item",
		"arguments": map[string]any{},
	})
	text, isErr := parseToolCallResult(raw)
	if isErr {
		t.Fatalf("proxy mode tool call returned error: %s", text)
	}
	if text == "" {
		t.Error("expected non-empty response from proxy mode tool call via daemon")
	}
}

func TestIntegrationDaemon_recoversAfterGracefulKill(t *testing.T) {
	t.Parallel()
	cfg := daemonForTest(t)
	cmd := startDaemon(t, cfg)
	tokenBefore := readDaemonToken(t, cfg)
	client := connectProxy(t, cfg)
	if e := client.execResult("svc", "get_item", nil); e.IsError {
		t.Fatalf("pre-kill call failed: %+v", e)
	}

	killDaemonProc(t, killDaemonParams{
		Command:   cmd,
		ConfigDir: cfg,
		Signal:    syscall.SIGTERM,
	})

	if e := client.execResultOnceStarted("svc", "get_item"); e.IsError {
		t.Fatalf("post-kill call did not recover: %+v", e)
	}
	if got := readDaemonToken(t, cfg); got != tokenBefore {
		t.Errorf("daemon token rotated across respawn: before=%q after=%q", tokenBefore, got)
	}
}

func TestIntegrationDaemon_recoversAfterSIGKILLWithStaleSocket(t *testing.T) {
	t.Parallel()
	cfg := daemonForTest(t)
	cmd := startDaemon(t, cfg)
	tokenBefore := readDaemonToken(t, cfg)
	client := connectProxy(t, cfg)
	if e := client.execResult("svc", "get_item", nil); e.IsError {
		t.Fatalf("pre-kill call failed: %+v", e)
	}

	killDaemonProc(t, killDaemonParams{
		Command:   cmd,
		ConfigDir: cfg,
		Signal:    syscall.SIGKILL,
	})
	// SIGKILL has no clean Close to unlink the socket, so the file is left stale; recovery must clear it.
	if _, err := os.Stat(socketPath(cfg)); err != nil {
		t.Fatalf("expected stale socket file to remain after SIGKILL, got: %v", err)
	}

	if e := client.execResultOnceStarted("svc", "get_item"); e.IsError {
		t.Fatalf("post-SIGKILL call did not recover despite stale socket: %+v", e)
	}
	if got := readDaemonToken(t, cfg); got != tokenBefore {
		t.Errorf("daemon token rotated across SIGKILL respawn: before=%q after=%q", tokenBefore, got)
	}
}

func TestIntegrationDaemon_manyClientsRecoverSingleWinner(t *testing.T) {
	t.Parallel()
	const n = 20
	cfg := daemonForTest(t)
	cmd := startDaemon(t, cfg)
	tokenBefore := readDaemonToken(t, cfg)

	clients := make([]*mcpClient, n)
	for i := range clients {
		clients[i] = connectProxy(t, cfg)
		if e := clients[i].execResult("svc", "get_item", nil); e.IsError {
			t.Fatalf("client %d pre-kill call failed: %+v", i, e)
		}
	}

	killDaemonProc(t, killDaemonParams{
		Command:   cmd,
		ConfigDir: cfg,
		Signal:    syscall.SIGKILL,
	})
	recoverAllClients(t, clients)

	if got := readDaemonToken(t, cfg); got != tokenBefore {
		t.Errorf("daemon token rotated across respawn: before=%q after=%q", tokenBefore, got)
	}
	// net.Listen on the socket guarantees one daemon survives the herd; the flock only collapses wasted spawns.
	if got := len(daemonPIDs(cfg)); got != 1 {
		t.Errorf("expected exactly one daemon after herd recovery, got %d", got)
	}
}

func recoverAllClients(t *testing.T, clients []*mcpClient) {
	t.Helper()
	var wg sync.WaitGroup
	errs := make([]string, len(clients))
	for i, c := range clients {
		wg.Add(1)
		go func(i int, c *mcpClient) {
			defer wg.Done()
			if e := c.execResultOnceStarted("svc", "get_item"); e.IsError {
				errs[i] = e.Text
			}
		}(i, c)
	}
	wg.Wait()
	for i, msg := range errs {
		if msg != "" {
			t.Errorf("client %d did not recover after kill: %s", i, msg)
		}
	}
}

// A respawned daemon serves calls before its upstreams reconnect, and answers those with the retryable
// server_starting; an agent retries that, so recovery means the call succeeds once the server is up.
func (c *mcpClient) execResultOnceStarted(server, tool string) nativeCallResult {
	c.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		e := c.execResult(server, tool, nil)
		if !strings.Contains(e.Text, `"server_starting"`) || time.Now().After(deadline) {
			return e
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestIntegrationDaemon_removedServerFile_dropsToolsWithoutRestart(t *testing.T) {
	t.Parallel()
	cfg := daemonForTest(t)
	startDaemon(t, cfg)
	client := connectProxy(t, cfg)
	client.sendNotification("notifications/initialized", nil)
	waitUntilListed(t, client, listing{tool: "svc__get_item", listed: true})

	if err := os.Remove(filepath.Join(cfg, "servers", "svc.yaml")); err != nil {
		t.Fatal(err)
	}

	waitUntilListed(t, client, listing{tool: "svc__get_item", listed: false})
}

func TestIntegrationDaemon_addedServer_listedWithoutRestart(t *testing.T) {
	t.Parallel()
	cfg := daemonForTest(t)
	startDaemon(t, cfg)
	client := connectProxy(t, cfg)
	client.sendNotification("notifications/initialized", nil)
	waitUntilListed(t, client, listing{tool: "svc__get_item", listed: true})

	fixtures := mockFixtureDir(t, map[string]string{"get_other": `{"id":2}`})
	add := exec.Command(miniBin, "--config", cfg, "add", "added", "--", fakemcpBin, "--fixtures", fixtures)
	if out, err := add.CombinedOutput(); err != nil {
		t.Fatalf("mini add: %v\n%s", err, out)
	}

	waitUntilListed(t, client, listing{tool: "added__get_other", listed: true})
}

type listing struct {
	tool   string
	listed bool
}

func waitUntilListed(t *testing.T, client *mcpClient, want listing) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for containsString(listedToolNames(t, client), want.tool) != want.listed {
		client.waitForNotification("notifications/tools/list_changed", time.Until(deadline))
	}
}
