package server

import (
	"maps"
	"reflect"
	"slices"
	"sync"

	"github.com/getfusi/mini/internal/config"
)

type serverProjections struct {
	mu       sync.RWMutex
	byServer map[string]map[string]*config.ProjectionConfig
}

func newServerProjections(loaded map[string]map[string]*config.ProjectionConfig) *serverProjections {
	return &serverProjections{byServer: cloneEachServer(loaded)}
}

func cloneEachServer(
	rules map[string]map[string]*config.ProjectionConfig,
) map[string]map[string]*config.ProjectionConfig {
	clones := make(map[string]map[string]*config.ProjectionConfig, len(rules))
	for server, tools := range rules {
		clones[server] = maps.Clone(tools)
	}
	return clones
}

func (p *serverProjections) ruleForTool(server, tool string) *config.ProjectionConfig {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return config.ProjectionForTool(p.byServer[server], tool)
}

func (p *serverProjections) exactRule(server, tool string) *config.ProjectionConfig {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.byServer[server][tool]
}

func (p *serverProjections) has(server string) bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.byServer[server] != nil
}

func (p *serverProjections) snapshot(server string) map[string]*config.ProjectionConfig {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return maps.Clone(p.byServer[server])
}

func (p *serverProjections) toolNamesByServer() map[string][]string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	names := make(map[string][]string, len(p.byServer))
	for server, tools := range p.byServer {
		names[server] = slices.AppendSeq(make([]string, 0, len(tools)), maps.Keys(tools))
	}
	return names
}

func (p *serverProjections) set(server, tool string, rule *config.ProjectionConfig) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if rule == nil {
		delete(p.byServer[server], tool)
		// An empty map would differ from a file with no projections, so the next poll would see a change.
		if len(p.byServer[server]) == 0 {
			delete(p.byServer, server)
		}
		return
	}
	if p.byServer[server] == nil {
		p.byServer[server] = make(map[string]*config.ProjectionConfig)
	}
	p.byServer[server][tool] = rule
}

func (p *serverProjections) seedIfAbsent(server string, configured map[string]*config.ProjectionConfig) {
	if configured == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.byServer[server] == nil {
		p.byServer[server] = maps.Clone(configured)
	}
}

func (p *serverProjections) forget(server string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.byServer, server)
}

func (p *serverProjections) setServer(server string, rules map[string]*config.ProjectionConfig) (changed bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if reflect.DeepEqual(p.byServer[server], rules) {
		return false
	}
	if rules == nil {
		delete(p.byServer, server)
	} else {
		p.byServer[server] = maps.Clone(rules)
	}
	return true
}
