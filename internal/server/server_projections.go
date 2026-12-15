package server

import (
	"maps"
	"sync"

	"github.com/getfusi/mini/internal/config"
)

type serverProjections struct {
	mu       sync.RWMutex
	byServer map[string]map[string]*config.ProjectionConfig
}

func (p *serverProjections) effectiveRule(server, tool string) *config.ProjectionConfig {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return config.ProjectionForTool(p.byServer[server], tool)
}

func (p *serverProjections) forServer(server string) map[string]*config.ProjectionConfig {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return maps.Clone(p.byServer[server])
}

func (p *serverProjections) toolNamesByServer() map[string][]string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	names := make(map[string][]string)
	for server, tools := range p.byServer {
		toolNames := make([]string, 0, len(tools))
		for tool := range tools {
			toolNames = append(toolNames, tool)
		}
		names[server] = toolNames
	}
	return names
}

func (p *serverProjections) set(server, tool string, rule *config.ProjectionConfig) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if rule == nil {
		delete(p.byServer[server], tool)
		return
	}
	if p.byServer[server] == nil {
		p.byServer[server] = make(map[string]*config.ProjectionConfig)
	}
	p.byServer[server][tool] = rule
}

func (p *serverProjections) setIfNone(server string, rules map[string]*config.ProjectionConfig) {
	if rules == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.byServer[server] == nil {
		p.byServer[server] = maps.Clone(rules)
	}
}

func (p *serverProjections) forget(server string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.byServer, server)
}

func (p *serverProjections) replaceAll(
	rules map[string]map[string]*config.ProjectionConfig,
	servers config.Servers,
) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for name, live := range p.byServer {
		if keepsLiveProjections(servers, name) {
			rules[name] = live
		}
	}
	p.byServer = rules
}
