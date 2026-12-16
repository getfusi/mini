//go:build integration

package integration_test

import (
	"bufio"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
	"github.com/getfusi/mini/internal/testutil"
)

func TestIntegrationServer_initialize(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	writeFakeServer(t, cfg, fakeServerParams{ServerName: "github", Fixtures: filepath.Join(fixturesDir, "github")})
	raw := startServer(t, cfg).mustCall("initialize", map[string]any{
		"protocolVersion": "2024-11-05",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "test", "version": "0"},
	})
	var result struct {
		ServerInfo struct {
			Name string `json:"name"`
		} `json:"serverInfo"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	if result.ServerInfo.Name != "mini" {
		t.Errorf("expected serverInfo.name=mini, got %q", result.ServerInfo.Name)
	}
}

func TestIntegrationServer_toolsListHasMinisOwnToolsAndEveryToolOfTheServer(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	writeFakeServer(t, cfg, fakeServerParams{ServerName: "github", Fixtures: filepath.Join(fixturesDir, "github")})
	names := toolNames(t, startServer(t, cfg).mustCall("tools/list", nil))
	for _, want := range []string{
		"config", "read", "github__list_pull_requests", "github__list_issues",
		"github__get_file_contents", "github__search_code",
	} {
		if !names[want] {
			t.Errorf("expected tool %q in tools/list, got: %v", want, names)
		}
	}
}

func toolNames(t *testing.T, toolsList json.RawMessage) map[string]bool {
	t.Helper()
	var result struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(toolsList, &result); err != nil {
		t.Fatal(err)
	}
	names := make(map[string]bool)
	for _, tool := range result.Tools {
		names[tool.Name] = true
	}
	return names
}

func TestIntegrationServer_execReturnsResponse(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	writeFakeServer(t, cfg, fakeServerParams{ServerName: "github", Fixtures: filepath.Join(fixturesDir, "github")})
	text := startServer(t, cfg).execTool("github", "list_pull_requests", nil)
	if !strings.Contains(text, `"number"`) {
		t.Errorf("expected data envelope in response, got: %q", text[:min(200, len(text))])
	}
}

func TestIntegrationServer_execWithProjection(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	writeFakeServer(t, cfg, fakeServerParams{ServerName: "github", Fixtures: filepath.Join(fixturesDir, "github")})
	configtest.WriteProjections(t, cfg, configtest.ProjectionFile{
		ServerName: "github",
		Tools: map[string]*config.ProjectionConfig{
			"list_pull_requests": {
				IncludeOnly: []string{"number", "title"},
			},
		},
	})

	rawFixture := testutil.ReadFile(t, filepath.Join(fixturesDir, "github", "list_pull_requests.json"))
	projected := startServer(t, cfg).execTool("github", "list_pull_requests", nil)
	if len(projected) >= len(rawFixture) {
		t.Errorf("projected (%d bytes) should be smaller than raw (%d bytes)", len(projected), len(rawFixture))
	}
	if !strings.Contains(projected, "number") {
		t.Errorf("projected response should contain 'number', got: %q", projected[:min(200, len(projected))])
	}
}

func startProxyServer(t *testing.T, configDir string) *mcpClient {
	t.Helper()
	return startProxyServerWithUnreachable(t, configDir, nil)
}

func startProxyServerWithUnreachable(t *testing.T, configDir string, unreachable []string) *mcpClient {
	t.Helper()
	stopDaemonsAtCleanup(t, configDir)
	cmd := exec.Command(miniBin, "--config", configDir, "connect", "--log-level", "error")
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
		stdin.Close()
		cmd.Process.Kill() //nolint:errcheck
		cmd.Wait()         //nolint:errcheck
	})
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 4<<20), 4<<20)
	c := &mcpClient{stdin: stdin, done: make(chan struct{}), t: t}
	go c.readLoop(scanner)
	c.mustCall("initialize", map[string]any{
		"protocolVersion": "2024-11-05",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "test", "version": "0"},
	})
	waitForServersConnected(t, c, connectableServers(t, configDir, unreachable))
	return c
}

// TestIntegrationProxy_initialize verifies that proxy mode responds to initialize and
// returns config and read in tools/list.
func TestIntegrationProxy_initialize(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	writeFakeServer(t, cfg, fakeServerParams{ServerName: "github", Fixtures: filepath.Join(fixturesDir, "github")})
	raw := startProxyServer(t, cfg).mustCall("tools/list", nil)
	var result struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	names := make(map[string]bool)
	for _, tool := range result.Tools {
		names[tool.Name] = true
	}
	for _, want := range []string{"config", "read", "github__list_pull_requests"} {
		if !names[want] {
			t.Errorf("proxy tools/list missing %q, got: %v", want, names)
		}
	}
}

// TestIntegrationProxy_callUpstreamTool verifies that a proxy-mode tool call routes
// correctly to the upstream and returns a result.
func TestIntegrationProxy_callUpstreamTool(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	writeFakeServer(t, cfg, fakeServerParams{ServerName: "github", Fixtures: filepath.Join(fixturesDir, "github")})
	client := startProxyServer(t, cfg)
	raw := client.mustCall("tools/call", map[string]any{
		"name":      "github__list_pull_requests",
		"arguments": map[string]any{},
	})
	text, isErr := parseToolCallResult(raw)
	if isErr {
		t.Fatalf("expected success, got error: %s", text)
	}
	if text == "" {
		t.Error("expected non-empty response from proxy tool call")
	}
}

func TestIntegrationProxy_toolsListAnnotationsPassthrough(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	dir := mockFixtureDir(t, map[string]string{
		"do_thing":        `{"ok":true}`,
		"do_thing.schema": `{"annotations":{"readOnlyHint":true,"title":"Do Thing"}}`,
	})
	writeFakeServer(t, cfg, fakeServerParams{ServerName: "svc", Fixtures: dir})

	raw := startProxyServer(t, cfg).mustCall("tools/list", nil)
	var result struct {
		Tools []struct {
			Name        string          `json:"name"`
			Annotations json.RawMessage `json:"annotations"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}

	for _, tool := range result.Tools {
		if tool.Name != "svc__do_thing" {
			continue
		}
		var ann struct {
			ReadOnlyHint bool   `json:"readOnlyHint"`
			Title        string `json:"title"`
		}
		if err := json.Unmarshal(tool.Annotations, &ann); err != nil {
			t.Fatalf("unmarshal annotations %s: %v", tool.Annotations, err)
		}
		if !ann.ReadOnlyHint || ann.Title != "svc: Do Thing" {
			t.Errorf("unexpected annotations: %s", tool.Annotations)
		}
		return
	}
	t.Error("svc__do_thing not found in proxy tools/list")
}

// It calls a tool rather than listing them: tools/list waits out the refusing server's 10 s startup hold, and
// TestIntegrationStartup_aHungUpstreamTimesOutWhileTheOthersServe covers the list after that hold.
func TestIntegrationServe_aServerRefusingConnectionsAtStartupLeavesTheOthersServing(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	writeFakeServer(t, cfg, fakeServerParams{ServerName: "github", Fixtures: filepath.Join(fixturesDir, "github")})
	configtest.WriteServer(t, cfg, config.ServerConfig{Name: "dead", Transport: "http", URL: "http://127.0.0.1:19998"})
	client := startServerWithUnreachable(t, cfg, []string{"dead"})
	if text := client.execTool("github", "list_pull_requests", nil); !strings.Contains(text, `"number"`) {
		t.Errorf("github's tool while dead refuses connections = %q, want its pull requests", text)
	}
}

// TestIntegrationProxy_unreachableUpstreamDoesNotExit is the proxy-mode equivalent.
func TestIntegrationProxy_unreachableUpstreamDoesNotExit(t *testing.T) {
	t.Parallel() // the list waits out the unreachable server's startup hold
	cfg := t.TempDir()
	writeFakeServer(t, cfg, fakeServerParams{ServerName: "github", Fixtures: filepath.Join(fixturesDir, "github")})
	configtest.WriteServer(t, cfg, config.ServerConfig{Name: "dead", Transport: "http", URL: "http://127.0.0.1:19998"})
	client := startProxyServerWithUnreachable(t, cfg, []string{"dead"})
	raw := client.mustCall("tools/list", nil)
	var result struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, tool := range result.Tools {
		if tool.Name == "github__list_pull_requests" {
			found = true
			break
		}
	}
	if !found {
		t.Error("expected github tools in proxy mode after partial startup failure")
	}
}

func writeGitHubServer(t *testing.T, cfg string, permissions *config.PermissionsConfig) {
	t.Helper()
	writeFakeServer(t, cfg, fakeServerParams{
		ServerName:  "github",
		Fixtures:    filepath.Join(fixturesDir, "github"),
		Permissions: permissions,
	})
}

type githubToolErrorParams struct {
	Client   *mcpClient
	ExecName string
	Tool     string
}

func execGitHubToolIsError(t *testing.T, p githubToolErrorParams) bool {
	t.Helper()
	raw := p.Client.mustCall("tools/call", map[string]any{
		"name":      p.ExecName,
		"arguments": map[string]any{"server": "github", "tool": p.Tool, "args": map[string]any{}},
	})
	var r struct {
		IsError bool `json:"isError"`
	}
	json.Unmarshal(raw, &r) //nolint:errcheck
	return r.IsError
}

func TestIntegrationServer_hiddenToolNotListed(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	writeFakeServer(t, cfg, fakeServerParams{
		ServerName: "github",
		Fixtures:   filepath.Join(fixturesDir, "github"),
		Permissions: &config.PermissionsConfig{
			Hidden: []string{"search_code"},
		},
	})
	text := startServer(t, cfg).listTools()
	if strings.Contains(text, `"name":"github__search_code"`) {
		t.Errorf("hidden tool 'search_code' should not appear in list output")
	}
	if !strings.Contains(text, "list_pull_requests") {
		t.Errorf("non-hidden tool 'list_pull_requests' should appear in list output")
	}
}

func TestIntegrationServer_configureProjectionOverride(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	writeFakeServer(t, cfg, fakeServerParams{ServerName: "github", Fixtures: filepath.Join(fixturesDir, "github")})
	client := startServer(t, cfg)
	client.setProjection(
		setProjectionParams{
			Server: "github",

			Tool: "list_pull_requests",

			Projection: map[string]any{"include_only": []string{"number"}},

			SessionOnly: true,
		},
	)

	rawFixture := testutil.ReadFile(t, filepath.Join(fixturesDir, "github", "list_pull_requests.json"))
	projected := client.execTool("github", "list_pull_requests", nil)
	if len(projected) >= len(rawFixture) {
		t.Errorf("configure-projected response (%d) should be smaller than raw (%d)", len(projected), len(rawFixture))
	}
}

func TestIntegrationServer_twoServersWithTheSameToolNameEachListItUnderTheirOwnName(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	for _, srv := range []string{"alpha", "beta"} {
		writeFakeServer(t, cfg, fakeServerParams{
			ServerName: srv,
			Fixtures:   mockFixtureDir(t, map[string]string{"do_thing": `{"ok":true}`}),
		})
	}
	names := toolNames(t, startServer(t, cfg).mustCall("tools/list", nil))
	for _, want := range []string{"alpha__do_thing", "beta__do_thing"} {
		if !names[want] {
			t.Errorf("tools/list is missing %q, got: %v", want, names)
		}
	}
}
