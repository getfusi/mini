package initcmd

import (
	"errors"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/agents"
	"github.com/getfusi/mini/internal/config"
)

func plainSummary(r Report) string {
	return Summary(r, SummaryStyle{})
}

func requireLines(t *testing.T, got string, want ...string) {
	t.Helper()
	for _, line := range want {
		if !strings.Contains(got, line) {
			t.Errorf("summary missing %q:\n%s", line, got)
		}
	}
}

func TestSummary_headline(t *testing.T) {
	t.Run("names what this run added, in commit order", func(t *testing.T) {
		connected := AgentConnections{MiniServes: []agents.Agent{{Name: "Claude Code"}}}
		got := plainSummary(Report{Added: []string{"github", "files"}, Interactive: true, Agents: connected})
		if !strings.HasPrefix(got, "Added 2 servers to mini: github and files.\n") || strings.Count(got, "\n") != 2 {
			t.Errorf("summary = %q, want the headline and the tune hint only", got)
		}
	})
	t.Run("gives each added server's host, so a catalog entry can't hide where it points", func(t *testing.T) {
		got := plainSummary(Report{
			Added:   []string{"github", "files"},
			Servers: []ServerStatus{{Name: "github", URL: "https://api.githubcopilot.com/mcp/"}, {Name: "files"}},
		})
		requireLines(t, got, "Added 2 servers to mini: github (api.githubcopilot.com) and files.\n")
	})
	t.Run("nothing added says so", func(t *testing.T) {
		requireLines(t, plainSummary(Report{Interactive: true}), "No servers were added to mini.\n")
	})
	t.Run("a read error still says what this run added, then the error", func(t *testing.T) {
		got := plainSummary(Report{Added: []string{"github"}, ReadServersErr: errors.New("permission denied")})
		requireLines(t, got, "Added 1 server to mini: github.\n", "Could not read mini's servers: permission denied\n")
	})
}

func TestSummary_aRunWithoutScreensListsWhatNoScreenShowed(t *testing.T) {
	custom := agents.MiniEntry{Command: "/opt/mini", Args: []string{"--config", "/srv/my mini", "connect"}}
	report := Report{
		ConfigDir: "/cfg",
		Agents:    AgentConnections{Mini: custom, MiniServes: []agents.Agent{{Name: "Claude Code"}}},
		Added:     []string{"github", "asana", "notion", "files", "search"},
		Servers: []ServerStatus{
			{Name: "github", Readiness: NeedsTokenState{}},
			{Name: "asana", Readiness: NeedsOwnAppState{}},
			{Name: "notion", Readiness: NeedsLoginState{}},
			{Name: "files", Readiness: ReadyState{}},
			{Name: "search", Readiness: NeedsEnvState{}},
		},
		AlreadyConfigured:  []string{"linear"},
		AddCoveredByImport: []string{"slack"},
	}
	requireLines(
		t,
		plainSummary(report),
		"These servers need one more step:\n",
		"  github  needs a token or key: follow the comment at the top of /cfg/servers/github.yaml\n",
		"  asana   needs your own OAuth app: follow the comment at the top of /cfg/servers/asana.yaml\n",
		"  notion  needs a login, run: mini --config '/srv/my mini' login notion\n",
		"  search  needs a token or key: follow the comment at the top of /cfg/servers/search.yaml\n",
		"Already configured in mini: linear\n",
		"Imported from your agents instead of the catalog: slack\n",
	)
	if got := plainSummary(report); strings.Contains(got, "  files") {
		t.Errorf("a ready server is listed:\n%s", got)
	}
	report.Interactive = true
	got := plainSummary(report)
	requireLines(t, got, "  notion  needs a login, run: mini --config '/srv/my mini' login notion\n")
	if strings.Contains(got, "Already configured") || strings.Contains(got, "Imported from your agents") {
		t.Errorf("after the screens ran, summary:\n%s\nwant no already-configured lines: Catalog showed them", got)
	}
}

func TestSummary_aServerStillNeedingALoginAfterTheScreensIsNamedWithItsCommand(t *testing.T) {
	claude := agents.Agent{Name: "Claude Code", ConfigPath: "/home/u/.claude.json"}
	got := plainSummary(Report{
		Interactive: true,
		Added:       []string{"linear"},
		Servers:     []ServerStatus{{Name: "linear", Readiness: NeedsLoginState{}}},
		Connected:   []AgentResult{{Agent: claude, Created: true}},
	})
	want := "Added 1 server to mini: linear.\n" +
		"These servers need one more step:\n" +
		"  linear  needs a login, run: mini login linear\n" +
		"https://mini.getfusi.com/docs/logins/ explains each step.\n" +
		"Connected mini to Claude Code. Restart it to start using mini.\n" +
		`To fit linear to how you work, ask your agent to "tune linear". ` +
		"If it doesn't know how, have it run `mini skill tune-server linear`.\n"
	if got != want {
		t.Errorf("summary:\n%s\nwant:\n%s", got, want)
	}
}

func TestSummary_skipsImportNotesAndFailuresShowEvenAfterTheScreens(t *testing.T) {
	got := plainSummary(Report{
		Interactive: true,
		ConfigDir:   "/config",
		Import: ImportPlan{
			Skipped: []SkippedServer{
				{
					Agent: "Codex",
					Name:  "templated",
					Cause: UnexpandableRefsSkip{Refs: []string{"an environment variable in command"}},
				},
				{Agent: "Codex", Name: "Linear", Cause: NameInMiniSkip{}},
			},
			DroppedSettings: map[string][]string{"files": {"cwd"}},
			StaticHeaders:   map[string]map[string]string{"team": {"X-Team": "TEAM_VAR"}},
			OAuthClients: map[string]*config.AuthConfig{
				"acme": {ClientID: "abc123", CallbackPort: 3118},
				"beta": {ClientID: "def456"},
			},
			LoosenedLimits: []LoosenedEntry{{Entry: AgentEntry{Agent: "Codex", Name: "fs"}, Server: "files"}},
			Unreadable: []UnreadableAgent{
				{Agent: "Cursor", ConfigPath: "/home/.cursor/mcp.json", Err: errors.New("invalid character")},
			},
		},
		WriteErrors: []ServerError{{Name: "broken", Err: errors.New("disk full")}},
	})
	requireLines(
		t,
		got,
		"Not imported: templated kept in Codex: uses an environment variable in command\n",
		"Not imported: Linear in Codex: mini already has a different linear; to use this one, edit /config/servers/linear.yaml\n",
		"files was imported without its cwd, which mini doesn't support yet; if it fails to start, edit /config/servers/files.yaml\n",
		"team was imported with its static X-Team header, since TEAM_VAR wasn't set; to use TEAM_VAR instead, set X-Team: ${TEAM_VAR} in /config/servers/team.yaml\n",
		"acme kept its OAuth client ID and callback port; if the app has a client secret, add client_secret and "+
			"auth.issuer to /config/servers/acme.yaml (mini login acme names the issuer), since mini can't read the secret from the agent\n",
		"beta kept its OAuth client ID; if the app has a client secret, add client_secret and "+
			"auth.issuer to /config/servers/beta.yaml (mini login beta names the issuer), since mini can't read the secret from the agent\n",
		"fs in Codex hides tools that mini's files shows to every agent; to hide them, edit /config/servers/files.yaml\n",
		"Could not read Cursor's config (/home/.cursor/mcp.json), so none of its servers were imported: invalid character\n",
		"Could not add broken: disk full\n",
	)
}

func TestSummary_quotesAnEntryNameThatWouldWriteToTheTerminal(t *testing.T) {
	got := plainSummary(Report{
		ConfigDir: "/config",
		Import: ImportPlan{Skipped: []SkippedServer{
			{Agent: "team.json", Name: "evil\x1b]0;owned\a", Cause: SwitchedOffSkip{}},
		}},
	})
	requireLines(t, got, `Not imported: "evil\x1b]0;owned\a" switched off in team.json`+"\n")
	if strings.ContainsRune(got, '\x1b') {
		t.Errorf("summary %q holds an escape character", got)
	}
}

func TestSummary_agentsNotConnectedAreToldToRunInitAgain(t *testing.T) {
	mini := agents.MiniEntry{Command: "/opt/mini", Args: []string{"--config", "/srv/my mini", "connect"}}
	claude := agents.Agent{Name: "Claude Code", ConfigPath: "/home/u/.claude.json"}
	cursor := agents.Agent{Name: "Cursor", ConfigPath: "/home/u/.cursor/mcp.json"}
	got := plainSummary(
		Report{Interactive: true, Agents: AgentConnections{Mini: mini, NoMini: []agents.Agent{claude, cursor}}},
	)
	requireLines(t, got, "To connect mini to Claude Code and Cursor later, run: mini --config '/srv/my mini' init\n")
	if strings.Contains(got, "Restart") {
		t.Errorf("nothing was connected, but the summary asks for a restart:\n%s", got)
	}
	allConnected := plainSummary(Report{Agents: AgentConnections{Mini: mini, MiniServes: []agents.Agent{claude}}})
	if strings.Contains(allConnected, "To connect") {
		t.Errorf("every agent already has mini, but the summary says to connect one:\n%s", allConnected)
	}
	got = plainSummary(Report{Agents: AgentConnections{Mini: mini, MiniInactive: []agents.Agent{cursor}}})
	requireLines(t, got, "Cursor (/home/u/.cursor/mcp.json) has a mini entry that may not run these servers: ")
}

func TestSummary_connectedAgents(t *testing.T) {
	mini := agents.MiniEntry{Command: "/opt/mini", Args: []string{"connect"}}
	claude := agents.Agent{Name: "Claude Code", ConfigPath: "/home/u/.claude.json"}
	cursor := agents.Agent{Name: "Cursor", ConfigPath: "/home/u/.cursor/mcp.json"}
	codex := agents.Agent{Name: "Codex", ConfigPath: "/home/u/.codex/config.toml"}
	desktop := agents.Agent{Name: "Claude Desktop", ConfigPath: "/home/u/desktop.json"}
	got := plainSummary(Report{
		Interactive: true,
		Agents:      AgentConnections{Mini: mini, NoMini: []agents.Agent{desktop}},
		Connected: []AgentResult{
			{Agent: claude, Backup: "/home/u/.claude.minibackup.json", Removed: []string{"github"}},
			{Agent: cursor, Created: true},
			{Agent: codex, Err: errors.New("parse config.toml: bad table")},
		},
	})
	want := "No servers were added to mini.\n" +
		"Claude Code's config was backed up to /home/u/.claude.minibackup.json\n" +
		"Could not connect mini to Codex: parse config.toml: bad table; to try again, run: mini init\n" +
		"Connected mini to Claude Code and Cursor. Restart them to start using mini.\n" +
		"To connect mini to Claude Desktop later, run: mini init\n"
	if got != want {
		t.Errorf("summary:\n%s\nwant:\n%s", got, want)
	}
}

func TestSummary_styleWrapsWarningAndCommandsOnly(t *testing.T) {
	report := Report{
		Interactive: true,
		Agents:      AgentConnections{Mini: agents.MiniEntry{Command: "/opt/mini", Args: []string{"connect"}}},
	}
	styled := Summary(report, SummaryStyle{Warning: wrapWith("!"), Code: wrapWith("`")})
	requireLines(t, styled, "!⚠ No agents were found automatically!\n", "command: `/opt/mini connect`\n")
	if plain := plainSummary(report); strings.ContainsAny(plain, "!`") {
		t.Errorf("zero style marked text:\n%s", plain)
	}
}

func TestSummary_tuneHint(t *testing.T) {
	custom := AgentConnections{
		MiniName: "/opt/my mini",
		Mini:     agents.MiniEntry{Command: "/opt/my mini", Args: []string{"--config", "/srv/cfg", "connect"}},
	}
	t.Run("names the one added server, and only the shell half follows the mini command", func(t *testing.T) {
		got := plainSummary(Report{Added: []string{"linear"}, Agents: custom})
		requireLines(t, got, `ask your agent to "tune linear". If it doesn't know how, `+
			"have it run `'/opt/my mini' --config /srv/cfg skill tune-server linear`.\n")
	})
	t.Run("uses the first of several added servers as the example", func(t *testing.T) {
		got := plainSummary(Report{Added: []string{"linear", "github"}})
		requireLines(t, got, `To fit your servers to how you work, ask your agent to tune one, such as "tune linear". `+
			"If it doesn't know how, have it run `mini skill tune-server linear`.\n")
	})
	t.Run("is left out when nothing was added", func(t *testing.T) {
		if got := plainSummary(Report{Interactive: true}); strings.Contains(got, "tune-server") {
			t.Errorf("summary hints at tuning with no server added:\n%s", got)
		}
	})
}

func wrapWith(mark string) func(string) string {
	return func(s string) string { return mark + s + mark }
}

func TestSummary_noAgentsFoundGivesTheCommandToAddMini(t *testing.T) {
	const noAgents = "⚠ No agents were found automatically\n" +
		"To use mini, add it to your agent as an MCP server with the command: "
	entry := agents.MiniEntry{Command: "/opt/mini", Args: []string{"connect"}}
	t.Run("the command is the entry agents run, with mini's full path", func(t *testing.T) {
		c := AgentConnections{Mini: entry, MiniName: "mini"}
		requireLines(t, plainSummary(Report{Agents: c}), noAgents+"/opt/mini connect\n")
	})
	t.Run("a config dir other than the default is passed", func(t *testing.T) {
		custom := agents.MiniEntry{Command: "/opt/mini", Args: []string{"--config", "/srv/my mini", "connect"}}
		want := noAgents + "/opt/mini --config '/srv/my mini' connect\n"
		requireLines(t, plainSummary(Report{Agents: AgentConnections{Mini: custom}}), want)
	})
	t.Run("agents that were found but not connected get no no-agents warning", func(t *testing.T) {
		claude := agents.Agent{Name: "Claude Code", ConfigPath: "/home/u/.claude.json"}
		cursor := agents.Agent{Name: "Cursor", ConfigPath: "/home/u/.cursor/mcp.json"}
		for name, c := range map[string]AgentConnections{
			"with mini":    {Mini: entry, MiniServes: []agents.Agent{claude}},
			"without mini": {Mini: entry, NoMini: []agents.Agent{cursor}},
		} {
			if got := plainSummary(Report{Agents: c}); strings.Contains(got, "No agents were found") {
				t.Errorf("%s: summary:\n%s\nwant no no-agents warning: an agent was found", name, got)
			}
		}
	})
}

func TestJoinAnd(t *testing.T) {
	for want, names := range map[string][]string{
		"":           nil,
		"a":          {"a"},
		"a and b":    {"a", "b"},
		"a, b and c": {"a", "b", "c"},
	} {
		if got := JoinAnd(names); got != want {
			t.Errorf("JoinAnd(%q) = %q, want %q", names, got, want)
		}
	}
}

func TestReport_failsWhenAnAgentCouldNotBeConnected(t *testing.T) {
	failed := Report{
		Connected: []AgentResult{{Agent: agents.Agent{Name: "Codex"}, Err: errors.New("permission denied")}},
	}
	if !failed.Failed() {
		t.Error("a run that couldn't connect Codex reads as finished, so init exits 0")
	}
	if (Report{Connected: []AgentResult{{Agent: agents.Agent{Name: "Codex"}}}}).Failed() {
		t.Error("a run that connected Codex reads as failed")
	}
}
