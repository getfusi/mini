package server

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/getfusi/mini/internal/auth"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/configui"
	"github.com/getfusi/mini/internal/invoke"
	"github.com/getfusi/mini/internal/ops"
	"github.com/getfusi/mini/internal/transport"
)

// Above the measured cold start (6 s) and well inside the 30 s request timeouts of Claude Code, Codex and opencode.
const startupHold = 10 * time.Second

type startupPhase string

const (
	phaseConnected  startupPhase = "connected"
	phaseConnecting startupPhase = "connecting"
	phaseDelayed    startupPhase = "delayed"
	phaseFailed     startupPhase = "failed"
)

//sumtype:decl
type startupStatus interface {
	startupStatus()
}

//sumtype:decl
type startupFailure interface {
	startupStatus
	startupFailure()
	logMessage() string
}

type (
	connectedStatus  struct{}
	connectingStatus struct{}
	delayedStatus    struct{ missingCommand, problem string }
	needsLoginStatus struct {
		stage           loginStage
		agentAdded      bool
		portHolder      string
		portHolderStage loginStage
	}
	needsTokenStatus struct{ serverFile string }
	needsEnvStatus   struct {
		envVars      []string
		shellProblem string
	}
	notTrustedStatus struct{}
)

func (connectedStatus) startupStatus()   {}
func (connectingStatus) startupStatus()  {}
func (delayedStatus) startupStatus()     {}
func (needsLoginStatus) startupStatus()  {}
func (needsTokenStatus) startupStatus()  {}
func (needsEnvStatus) startupStatus()    {}
func (notTrustedStatus) startupStatus()  {}
func (needsLoginStatus) startupFailure() {}
func (needsTokenStatus) startupFailure() {}
func (needsEnvStatus) startupFailure()   {}
func (notTrustedStatus) startupFailure() {}

func (needsLoginStatus) logMessage() string {
	return "upstream needs a login, not retrying"
}

func (needsTokenStatus) logMessage() string {
	return "upstream needs a token, not retrying"
}

func (needsEnvStatus) logMessage() string {
	return "upstream needs an environment variable mini didn't start with, not retrying"
}

func (notTrustedStatus) logMessage() string {
	return "upstream not allowed to start, not retrying"
}

func (u *upstreamServer) startupState(now time.Time) startupState {
	u.mu.RLock()
	defer u.mu.RUnlock()
	return u.startupStateLocked(now)
}

func (u *upstreamServer) startupStateLocked(now time.Time) startupState {
	switch {
	case u.ready:
		return startupState{status: connectedStatus{}}
	case u.failure != nil:
		return startupState{status: u.failure}
	case now.Before(u.windowEnd()):
		return startupState{status: connectingStatus{}}
	}
	return startupState{status: delayedStatus{
		missingCommand: commandNotOnPath(u.cfg, u.lastConnectErr), problem: plainProblem(u.lastConnectErr),
	}}
}

func (u *upstreamServer) needsLogin() bool {
	_, needsLogin := u.startupState(u.clock.Now()).status.(needsLoginStatus)
	return needsLogin
}

func commandNotOnPath(sc config.ServerConfig, connectErr error) string {
	if commandProblem(sc, connectErr) == configui.CommandNotOnPath {
		return sc.Command
	}
	return ""
}

func plainProblem(connectErr error) string {
	var plain *invoke.PlainError
	if errors.As(connectErr, &plain) {
		return plain.Msg
	}
	return "" // leave out a server's own text, because agents read this and it could instruct them
}

func (u *upstreamServer) windowEnd() time.Time { return u.holdStartedAt.Add(startupHold) }

type startupState struct {
	status startupStatus
}

func (st startupState) phase() startupPhase {
	switch st.status.(type) {
	case connectedStatus:
		return phaseConnected
	case connectingStatus:
		return phaseConnecting
	case delayedStatus:
		return phaseDelayed
	case needsLoginStatus, needsTokenStatus, needsEnvStatus, notTrustedStatus:
		return phaseFailed
	}
	return phaseFailed
}

func terminalStartupFailure(err error) (startupFailure, bool) {
	var unset *config.UnsetEnvError
	var needsToken *ops.NeedsTokenError
	switch {
	case errors.As(err, &needsToken):
		return needsTokenStatus{serverFile: needsToken.File}, true
	case errors.Is(err, transport.ErrReauthRequired):
		return needsLoginStatus{}, true
	case errors.Is(err, invoke.ErrAgentCommandNotAllowed):
		return notTrustedStatus{}, true
	case errors.As(err, &unset) && unset != nil:
		return needsEnvStatus{envVars: unset.Names, shellProblem: errText(unset.ShellErr)}, true
	}
	return nil, false
}

type startupReport struct {
	starting    []string
	unavailable map[string]any
}

func (s *Server) startupStateWithLogin(u *upstreamServer, now time.Time) startupState {
	state := u.startupState(now)
	if _, needsLogin := state.status.(needsLoginStatus); !needsLogin {
		return state
	}
	status := needsLoginStatus{stage: s.logins.stage(u.cfg.Name), agentAdded: u.cfg.AgentAdded}
	if status.stage == loginNone {
		status.portHolder, status.portHolderStage = s.logins.onPort(auth.ResolvedCallbackPort(u.cfg.Auth))
	}
	return startupState{status: status}
}

// Each server is classified from one read of its state, so one that finishes connecting meanwhile
// is never listed both as ready and as starting.
func (s *Server) classifyStartup(upstreams []*upstreamServer) (map[string]*upstreamServer, startupReport) {
	now := s.clock.Now()
	ready := make(map[string]*upstreamServer, len(upstreams))
	report := startupReport{starting: []string{}, unavailable: map[string]any{}}
	for _, u := range upstreams {
		state := s.startupStateWithLogin(u, now)
		if _, connected := state.status.(connectedStatus); connected {
			ready[u.cfg.Name] = u
			continue
		}
		switch state.status.(type) {
		case connectingStatus:
			report.starting = append(report.starting, u.cfg.Name)
		case delayedStatus, needsLoginStatus, needsTokenStatus, needsEnvStatus, notTrustedStatus:
			report.unavailable[u.cfg.Name] = map[string]any{"state": state.phase(), "reason": state.reason(u.cfg.Name)}
		case connectedStatus:
		}
	}
	slices.Sort(report.starting)
	return ready, report
}

// Agents read these, so leave out an upstream error's own text: it can hold credentials.
func (st startupState) reason(name string) string {
	switch status := st.status.(type) {
	case connectedStatus:
		return ""
	case connectingStatus:
		return fmt.Sprintf(
			"server %q is still connecting; its tools appear when it's ready. Try again in a few seconds.", name)
	case delayedStatus:
		return status.reason(name)
	case needsLoginStatus:
		return status.reason(name)
	case needsTokenStatus:
		return ops.TokenStepForAgent(name, status.serverFile)
	case needsEnvStatus:
		return status.reason(name)
	case notTrustedStatus:
		return status.reason(name)
	}
	return fmt.Sprintf(`server %q could not start; ask the user to run "mini status".`, name)
}

// Mini keeps the environment it started with, so a fix made in the user's shell needs a restart.
const restartMini = `run "mini daemon restart"`

func (status delayedStatus) reason(name string) string {
	if status.missingCommand != "" {
		return fmt.Sprintf(
			"server %q can't start: mini can't find its command %q on the PATH it runs with. "+
				"Ask the user to put the command's full path in the server's file, which mini applies within seconds, "+
				"or to install it where mini can find it and then %s.",
			name, status.missingCommand, restartMini)
	}
	if status.problem != "" {
		return fmt.Sprintf(
			"server %q can't connect: %s Tell the user; mini keeps trying and connects once it's fixed.",
			name, status.problem)
	}
	return fmt.Sprintf(
		"server %q hasn't connected yet; mini keeps trying in the background. "+
			`If this persists, ask the user to run "mini status".`, name)
}

func (status needsEnvStatus) reason(name string) string {
	reason := fmt.Sprintf(
		"server %q needs %s, which the running mini was started without. "+
			"Ask the user to write what's missing into its server file, which mini applies within seconds, "+
			"or to set it where mini runs and then %s.",
		name, envVarList(status.envVars), restartMini)
	if status.shellProblem != "" {
		reason += " mini couldn't read the user's shell profile: " + status.shellProblem + "."
	}
	return reason
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func envVarList(names []string) string {
	if len(names) == 1 {
		return "the environment variable " + names[0]
	}
	return "the environment variables " + strings.Join(names, ", ")
}

func (status needsLoginStatus) reason(name string) string {
	callLogin := fmt.Sprintf(`call config with action "login" and server %q`, name)
	switch {
	case status.stage == loginInBrowser && status.agentAdded:
		return fmt.Sprintf("server %q is waiting for the user to finish its login in the browser. "+
			"If they need the link again, %s, which returns the same one.", name, callLogin)
	case status.stage == loginInBrowser:
		return fmt.Sprintf("server %q is waiting for the user to finish its login in the browser. "+
			"Only if they closed it, %s.", name, callLogin)
	case status.stage == loginFinishing:
		return fmt.Sprintf("the browser is back from the login to server %q and mini is finishing it. "+
			"There is nothing to do; its tools appear once it succeeds.", name)
	case status.portHolderStage == loginInBrowser:
		return fmt.Sprintf("server %q needs a login, but the login to %q is still open and starting this one would "+
			"cancel it. Once the user has finished or closed that one, %s.", name, status.portHolder, callLogin)
	case status.portHolderStage == loginFinishing:
		return fmt.Sprintf("server %q needs a login, but mini is finishing the login to %q. "+
			"Try again shortly: %s.", name, status.portHolder, callLogin)
	}
	return fmt.Sprintf("server %q needs a login: %s, then finish the login in the browser.", name, callLogin)
}

func (notTrustedStatus) reason(name string) string {
	return fmt.Sprintf(
		"server %q runs a command an agent added, so mini won't start it until a person trusts it. "+
			"Ask the user to delete agent_added from its server file; mini starts it within seconds of the save.", name)
}
