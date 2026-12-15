//go:build test

package server

import (
	"testing"

	"github.com/getfusi/mini/internal/config"
)

func TestServerProjections_aLiveRuleSetDoesNotWriteIntoTheConfigItWasSeededFrom(t *testing.T) {
	srv := newInternalTestServer(t)
	rules := map[string]*config.ProjectionConfig{"getData": {Alias: "fetch"}}

	srv.projections.seedIfAbsent("svc", rules)
	srv.projections.set("svc", "listItems", &config.ProjectionConfig{})

	if len(rules) != 1 || rules["listItems"] != nil {
		t.Errorf("the config's rules = %v, want only getData: a live set_projection wrote into them", rules)
	}
}

func TestServerProjections_aLiveRuleSetDoesNotWriteIntoTheRulesItWasReloadedFrom(t *testing.T) {
	srv := newInternalTestServer(t)
	rules := map[string]*config.ProjectionConfig{"getData": {Alias: "fetch"}}

	srv.projections.reload(map[string]map[string]*config.ProjectionConfig{"svc": rules}, config.Servers{})
	srv.projections.set("svc", "listItems", &config.ProjectionConfig{})

	if len(rules) != 1 || rules["listItems"] != nil {
		t.Errorf("the reloaded rules = %v, want only getData: a live set_projection wrote into them", rules)
	}
}
