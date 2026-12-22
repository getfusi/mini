package initcmd

import (
	"errors"
	"fmt"
	"strings"

	"github.com/getfusi/mini/internal/auth"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/ops"
)

//sumtype:decl
type Readiness interface {
	readiness()
}

type (
	ReadyState        struct{}
	NeedsLoginState   struct{}
	NeedsTokenState   struct{}
	TokenRefusedState struct{}
	NeedsOwnAppState  struct{}
	NeedsEnvState     struct{ Names []string }
)

func (ReadyState) readiness()        {}
func (NeedsLoginState) readiness()   {}
func (NeedsTokenState) readiness()   {}
func (TokenRefusedState) readiness() {}
func (NeedsOwnAppState) readiness()  {}
func (NeedsEnvState) readiness()     {}

// ServerStatus is one enabled server and what the user still has to do before it works.
type ServerStatus struct {
	Name      string
	URL       string
	Readiness Readiness
}

// Ready treats an absent readiness as the default ready state.
func (s ServerStatus) Ready() bool {
	if s.Readiness == nil {
		return true
	}
	_, ready := s.Readiness.(ReadyState)
	return ready
}

func (s ServerStatus) NeedsLogin() bool {
	_, needs := s.Readiness.(NeedsLoginState)
	return needs
}

func (s ServerStatus) NeedsOwnApp() bool {
	_, needs := s.Readiness.(NeedsOwnAppState)
	return needs
}

// CheckFindings is what a run's checks learned that no server file says.
type CheckFindings struct {
	// NoSelfRegistration names the servers whose authorization server lets no client register itself.
	NoSelfRegistration map[string]bool
	// NeedsCredential names the servers that refused the probe without an OAuth challenge.
	NeedsCredential map[string]bool
}

// ServerStatuses judges every enabled server as mini would load it, with what the run's checks found.
func ServerStatuses(configDir string, findings CheckFindings) ([]ServerStatus, error) {
	servers, err := config.LoadServers(configDir)
	if err != nil {
		return nil, err
	}
	var statuses []ServerStatus
	for _, sc := range servers.Loaded {
		if sc.IsEnabled() {
			statuses = append(statuses, serverStatus(configDir, sc, findings))
		}
	}
	return statuses, nil
}

func serverStatus(configDir string, sc config.ServerConfig, findings CheckFindings) ServerStatus {
	status := ServerStatus{Name: sc.Name, URL: sc.URL, Readiness: ReadyState{}}
	switch {
	case sc.UnsetEnv != nil:
		status.Readiness = envReadiness(sc.UnsetEnv)
	case holdsTokenPlaceholder(sc):
		status.Readiness = NeedsTokenState{}
	case findings.NeedsCredential[sc.Name] && sendsOwnCredential(sc):
		status.Readiness = TokenRefusedState{}
	case findings.NeedsCredential[sc.Name]:
		status.Readiness = NeedsTokenState{}
	case holdsAppPlaceholder(sc):
		status.Readiness = NeedsOwnAppState{}
	case sc.UsesOAuthLogin() && needsLogin(configDir, sc):
		status.Readiness = NeedsLoginState{}
		if ops.NeedsToken(sc) || (sc.Auth.ClientID == "" && findings.NoSelfRegistration[sc.Name]) {
			status.Readiness = NeedsTokenState{}
		}
	}
	return status
}

// A refreshable token needs no login; ReadTokenState already counts it as usable.
func needsLogin(configDir string, sc config.ServerConfig) bool {
	//nolint:errcheck // Unreadable token state conservatively requires login.
	state, _ := auth.ReadTokenState(configDir, sc)
	return state.NeedsLogin()
}

// Step says what the server still needs; a missing variable and a refused token get mini status's remedy.
func (s ServerStatus) Step(file, login string) string {
	switch readiness := s.Readiness.(type) {
	case ReadyState, nil:
		return ""
	case NeedsLoginState:
		return "needs a login, run: " + login
	case NeedsOwnAppState:
		return "needs your own OAuth app: follow the comment at the top of " + file
	case TokenRefusedState:
		return "turned mini away (401): check the token in " + file
	case NeedsEnvState:
		if len(readiness.Names) > 0 {
			return fmt.Sprintf("needs %s, which isn't set; %s",
				strings.Join(readiness.Names, ", "), config.UnsetEnvRemedy(readiness.Names, file))
		}
	case NeedsTokenState:
	}
	return fmt.Sprintf("needs a token or key: add it to %s as %s shows", file, ops.TokenDocsURL)
}

func sendsOwnCredential(sc config.ServerConfig) bool {
	return sc.IsHTTPTransport() && !sc.AgentAdded && !sc.UsesOAuthLogin() && !ops.MayNeedOAuth(sc)
}

func envReadiness(err error) NeedsEnvState {
	var unset *config.UnsetEnvError
	if errors.As(err, &unset) && unset != nil {
		return NeedsEnvState{Names: unset.Names}
	}
	return NeedsEnvState{}
}
