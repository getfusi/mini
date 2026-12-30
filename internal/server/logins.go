package server

import (
	"fmt"
	"sync"

	"github.com/getfusi/mini/internal/config"
)

type logins struct {
	mu     sync.Mutex
	byName map[string]*authFlowState
	group  goroutineGroup
}

func newLogins() *logins {
	return &logins{byName: make(map[string]*authFlowState)}
}

func (l *logins) store(flow *authFlowState) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.byName[flow.server] = flow
}

func (l *logins) cancel(name string, reason error) {
	l.cancelWhere(func(flow *authFlowState) bool { return flow.server == name }, reason)
}

// cancelOnPort leaves a login the browser already came back to, so an approved sign-in isn't thrown away.
func (l *logins) cancelOnPort(port int, reason error) bool {
	return l.cancelWhere(func(flow *authFlowState) bool {
		return !flow.committed && // a committed login has already released its port
			flow.login.CallbackPort() == port && !flow.login.CallbackReceived()
	}, reason)
}

func (l *logins) cancelWhere(matches func(*authFlowState) bool, reason error) bool {
	l.mu.Lock()
	var stopping []*authFlowState
	for name, flow := range l.byName {
		if !matches(flow) {
			continue
		}
		delete(l.byName, name)
		// A committed login is here only during its own replace, under the name's lock: it succeeded, so it stays.
		if !flow.committed {
			flow.markCancelledLocked(reason)
			stopping = append(stopping, flow)
		}
	}
	l.mu.Unlock()
	for _, flow := range stopping {
		flow.stop()
	}
	return len(stopping) > 0
}

// reusable returns the server's open login when finishing it in the browser would still log in to sc.
func (l *logins) reusable(sc config.ServerConfig) *authFlowState {
	l.mu.Lock()
	defer l.mu.Unlock()
	flow := l.byName[sc.Name]
	if flow == nil || flow.committed || flow.login.CallbackReceived() || flow.login.MatchesConfig(sc) != nil {
		return nil
	}
	return flow
}

func (l *logins) openOnPort(port int) (server string, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for name, flow := range l.byName {
		if !flow.committed && flow.login.CallbackPort() == port {
			return name, true
		}
	}
	return "", false
}

type loginStage int

const (
	loginNone loginStage = iota
	loginInBrowser
	loginFinishing
)

func (l *logins) stage(name string) loginStage {
	l.mu.Lock()
	defer l.mu.Unlock()
	switch flow := l.byName[name]; {
	case flow == nil:
		return loginNone
	case flow.committed:
		return loginFinishing
	}
	return loginInBrowser
}

func (l *logins) cancelUncommitted(flow *authFlowState) {
	l.mu.Lock()
	current := l.byName[flow.server] == flow && !flow.committed
	if current {
		flow.markCancelledLocked(errLoginRequestEnded)
		delete(l.byName, flow.server)
	}
	l.mu.Unlock()
	if current {
		flow.stop()
	}
}

func (l *logins) clear(flow *authFlowState) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.byName[flow.server] == flow {
		delete(l.byName, flow.server)
	}
}

func (l *logins) beginCommit(flow *authFlowState) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	flow.committed = flow.cancelReason == nil
	return flow.committed
}

func (l *logins) cancelledOr(flow *authFlowState, err error) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if flow.cancelReason != nil {
		return fmt.Errorf("login cancelled: %w", flow.cancelReason)
	}
	return err
}

func (l *logins) close() {
	l.group.markStopped()
	l.mu.Lock()
	flows := l.byName
	l.byName = make(map[string]*authFlowState)
	l.mu.Unlock()
	for _, flow := range flows {
		flow.cancel()
	}
}

func (l *logins) start(run func()) bool { return l.group.Go(run) }

func (l *logins) wait() { l.group.Wait() }
