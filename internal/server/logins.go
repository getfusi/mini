package server

import (
	"fmt"
	"iter"
	"maps"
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

func (l *logins) cancelOnPort(port int, reason error) bool {
	return l.cancelWhere(func(flow *authFlowState) bool {
		return flow.stageLocked() == loginInBrowser && flow.login.CallbackPort() == port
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

type loginStage int

const (
	loginNone loginStage = iota
	loginInBrowser
	loginFinishing
)

func (f *authFlowState) stageLocked() loginStage {
	switch {
	case f == nil:
		return loginNone
	case f.committed || f.login.CallbackReceived():
		// Starting again after the callback would throw away an approval.
		return loginFinishing
	}
	return loginInBrowser
}

func (l *logins) stage(name string) loginStage {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.byName[name].stageLocked()
}

func (l *logins) stageOf(flow *authFlowState) loginStage {
	l.mu.Lock()
	defer l.mu.Unlock()
	return flow.stageLocked()
}

func (l *logins) openLoginMatching(sc config.ServerConfig) *authFlowState {
	l.mu.Lock()
	defer l.mu.Unlock()
	flow := l.byName[sc.Name]
	if flow == nil || flow.login.MatchesConfig(sc) != nil {
		return nil
	}
	return flow
}

func (l *logins) onPort(port int) (server string, stage loginStage) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return loginOnPort(port, maps.Values(l.byName))
}

func loginOnPort(port int, flows iter.Seq[*authFlowState]) (server string, stage loginStage) {
	for flow := range flows {
		if flow.committed || flow.login.CallbackPort() != port {
			continue
		}
		if flowStage := flow.stageLocked(); flowStage == loginInBrowser {
			return flow.server, flowStage
		}
		server, stage = flow.server, loginFinishing
	}
	return server, stage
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
