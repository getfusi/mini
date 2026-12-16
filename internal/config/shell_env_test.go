package config_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
)

func useShellEnv(t *testing.T, env config.ShellEnv) {
	t.Helper()
	config.UseShellEnv(env)
	t.Cleanup(func() { config.UseShellEnv(config.ShellEnv{}) })
}

func writeTokenServers(t *testing.T, dir, envVar string) {
	t.Helper()
	header := map[string]string{"Authorization": "Bearer ${" + envVar + "}"}
	configtest.WriteServer(t, dir, config.ServerConfig{Name: "mine", URL: "https://example.com/mcp", Headers: header})
	configtest.WriteServer(t, dir, config.ServerConfig{
		Name: "agents", URL: "https://example.com/mcp", Headers: header, AgentAdded: true,
	})
}

func TestLoadServers_ShellEnv_FillsOnlyServersTheUserWrote(t *testing.T) {
	dir := t.TempDir()
	writeTokenServers(t, dir, "MINI_TEST_SHELL_ONLY")
	useShellEnv(t, config.ShellEnv{Vars: map[string]string{"MINI_TEST_SHELL_ONLY": "synthetic-token"}})

	servers := mustLoadServers(t, dir)

	mine, _ := servers.Find("mine")
	if mine.UnsetEnv != nil || mine.Headers["Authorization"] != "Bearer synthetic-token" {
		t.Errorf("mine = %+v, want its header filled from the shell", mine)
	}
	agents, _ := servers.Find("agents")
	if agents.UnsetEnv == nil || agents.Headers["Authorization"] != "Bearer ${MINI_TEST_SHELL_ONLY}" {
		t.Errorf("agents = %+v, want an agent-added server to get nothing from the shell", agents)
	}
}

func TestLoadServers_ShellEnvFailed_SaysWhyOnlyForServersTheUserWrote(t *testing.T) {
	dir := t.TempDir()
	writeTokenServers(t, dir, "MINI_TEST_SHELL_MISSING")
	useShellEnv(t, config.ShellEnv{Err: errors.New("/bin/zsh timed out after 10s")})

	servers := mustLoadServers(t, dir)

	mine, _ := servers.Find("mine")
	want := "server mine: headers.Authorization: MINI_TEST_SHELL_MISSING isn't set where mini runs, " +
		"and reading your shell profile failed: /bin/zsh timed out after 10s; " +
		"export MINI_TEST_SHELL_MISSING and run `mini daemon restart`, or write it into " + config.ServerPath(dir, "mine")
	if mine.UnsetEnv == nil || mine.UnsetEnv.Error() != want {
		t.Errorf("mine.UnsetEnv = %v, want %q", mine.UnsetEnv, want)
	}
	agents, _ := servers.Find("agents")
	var unset *config.UnsetEnvError
	if !errors.As(agents.UnsetEnv, &unset) || unset.ShellErr != nil {
		t.Errorf(
			"agents.UnsetEnv = %v, want no shell error, since its variables are never read from the shell",
			agents.UnsetEnv,
		)
	}
}

func TestMissingEnvNames_ListsUnsetNamesFromEnabledServersTheUserWrote(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MINI_TEST_SET", "set")
	off := false
	configtest.WriteServer(t, dir, config.ServerConfig{
		Name:    "mine",
		URL:     "https://example.com/mcp",
		Headers: map[string]string{"X-A": "${MINI_TEST_SET}", "X-B": "${MINI_TEST_HEADER_UNSET}"},
		Env:     []string{"T=${MINI_TEST_ENV_UNSET}", "U=${MINI_TEST_HEADER_UNSET}"},
	})
	configtest.WriteServer(t, dir, config.ServerConfig{
		Name: "agents", URL: "https://example.com/mcp", Headers: map[string]string{"X": "${MINI_TEST_AGENT_UNSET}"},
		AgentAdded: true,
	})
	configtest.WriteServer(t, dir, config.ServerConfig{
		Name: "off", URL: "https://example.com/mcp", Headers: map[string]string{"X": "${MINI_TEST_OFF_UNSET}"},
		Enabled: &off,
	})

	got := config.MissingEnvNames(mustLoadServers(t, dir).Loaded)

	slices.Sort(got)
	if want := []string{"MINI_TEST_ENV_UNSET", "MINI_TEST_HEADER_UNSET"}; !slices.Equal(got, want) {
		t.Errorf("MissingEnvNames = %v, want %v", got, want)
	}
}
