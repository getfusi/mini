package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/configui"
	"github.com/getfusi/mini/internal/daemon"
	"github.com/getfusi/mini/internal/ops"
)

const (
	agentsViewNote   = "What your agents see, from the running mini:"
	terminalViewNote = "mini isn't running for any agent yet, so this checked each server from this terminal."
	olderDaemonNote  = "The running mini is an older version that can't report what your agents see, so this " +
		"checked each server from this terminal. Run `mini daemon restart` to update it."
	unansweredNote = "The running mini didn't answer, so this checked each server from this terminal. " +
		"Run `mini daemon restart` if your agents can't reach their tools."
)

var errOlderDaemon = errors.New("the running mini doesn't report its status")

func terminalNoteFor(fetchErr error) string {
	switch {
	case errors.Is(fetchErr, daemon.ErrNotRunning):
		return terminalViewNote
	case errors.Is(fetchErr, errOlderDaemon):
		return olderDaemonNote
	}
	return unansweredNote
}

func fetchDaemonStatus(configDir string) (configui.StatusReport, error) {
	if daemon.CheckSocketPath(configDir) != nil || !daemon.Running(configDir) {
		return configui.StatusReport{}, daemon.ErrNotRunning
	}
	token, err := daemon.ReadToken(configDir)
	if err != nil {
		return configui.StatusReport{}, err
	}
	return requestDaemonStatus(daemon.SocketPath(configDir), token)
}

func requestDaemonStatus(socket, token string) (configui.StatusReport, error) {
	var report configui.StatusReport
	req, err := http.NewRequest(http.MethodGet, "http://localhost"+daemon.StatusPath, nil)
	if err != nil {
		return report, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := daemon.SocketClient(socket, 5*time.Second).Do(req)
	if err != nil {
		return report, err
	}
	defer resp.Body.Close() //nolint:errcheck // the decoded report is all that's needed
	switch resp.StatusCode {
	case http.StatusOK:
		return report, json.NewDecoder(resp.Body).Decode(&report)
	case http.StatusNotFound:
		return report, errOlderDaemon
	}
	return report, fmt.Errorf("mini answered HTTP %d", resp.StatusCode)
}

type daemonStatusParams struct {
	Out     io.Writer
	Warn    io.Writer
	Servers config.Servers
	Report  configui.StatusReport
}

func printDaemonStatus(p daemonStatusParams) (bool, error) {
	if _, err := fmt.Fprintln(p.Out, agentsViewNote); err != nil {
		return false, fmt.Errorf("write status note: %w", err)
	}
	if p.Report.SettingsError != "" {
		printNotice(p.Warn, "mini: %s\n", p.Report.SettingsError)
	}
	w, err := startStatusTable(p.Out, p.Servers.Broken)
	if err != nil {
		return false, err
	}
	anyFailed := len(p.Servers.Broken) > 0
	for _, sc := range p.Servers.Loaded {
		row := withProjectionsProblem(daemonStatusRow(sc, p.Report))
		if err := printStatusRow(w, row); err != nil {
			return anyFailed, err
		}
		anyFailed = row.failed || anyFailed
	}
	if err := w.Flush(); err != nil {
		return anyFailed, fmt.Errorf("flush status table: %w", err)
	}
	return anyFailed, nil
}

func daemonStatusRow(sc config.ServerConfig, report configui.StatusReport) statusRow {
	row := statusRow{config: sc, status: "disabled", tools: "-"}
	if !sc.IsEnabled() {
		return row
	}
	for _, view := range report.Servers {
		if view.Name == sc.Name {
			row.status, row.failed = daemonServerStatus(view)
			if view.State == configui.StateReady {
				row.tools = strconv.Itoa(view.ToolCount)
			}
			return row
		}
	}
	row.status = "not loaded yet; the running mini picks it up within seconds"
	return row
}

func daemonServerStatus(v configui.ServerView) (status string, failed bool) {
	file := v.ConfigFile
	if file == "" {
		file = v.Name + "'s server file"
	}
	switch v.State {
	case configui.StateReady:
		return "ok", false
	case configui.StateNeedsLogin:
		return fmt.Sprintf("needs a login; run `mini login %s`", v.Name), true
	case configui.StateNeedsToken:
		return ops.TokenStep(v.Name, file), true
	case configui.StateLoggingIn:
		return "logging in", false
	case configui.StateDisabled:
		return "disabled", false
	case configui.StateFailed:
		return failedServerStatus(v, file), true
	case configui.StateConnecting:
		return connectingServerStatus(v, file)
	}
	return "error: run `mini config " + v.Name + "` to see why", true
}

func failedServerStatus(v configui.ServerView, file string) string {
	switch {
	case len(v.MissingEnv) > 0:
		return missingEnvStatus(v, file)
	case v.Untrusted:
		return "error: an agent added it; delete agent_added from " + file + " to trust it"
	case v.Unreadable:
		return "error: mini can't read " + file
	}
	return "error: run `mini config " + v.Name + "` to see why"
}

func missingEnvStatus(v configui.ServerView, file string) string {
	status := fmt.Sprintf("error: needs %s, which the running mini was started without; %s",
		strings.Join(v.MissingEnv, ", "), config.UnsetEnvRemedy(v.MissingEnv, file))
	if v.ShellProfileError != "" {
		status += fmt.Sprintf(
			". mini couldn't read your shell profile (%s); open a new terminal to see what's slow or failing",
			v.ShellProfileError)
	}
	return status
}

func connectingServerStatus(v configui.ServerView, file string) (string, bool) {
	switch {
	case v.CommandProblem == configui.CommandNotOnPath:
		return fmt.Sprintf(
			"error: the running mini can't find `%s` on its PATH; install it where mini can find it and "+
				"run `mini daemon restart`, or put its full path in %s", v.Command, file), true
	case v.CommandProblem != "":
		return fmt.Sprintf("error: the running mini can't run `%s` (%s); fix command in %s",
			v.Command, v.CommandProblem, file), true
	case v.LastError != "":
		return "error: " + v.LastError, true
	case v.Retrying:
		return "error: hasn't connected yet; mini keeps trying", true
	}
	return "connecting", false
}
