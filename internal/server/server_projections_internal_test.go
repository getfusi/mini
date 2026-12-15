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

func TestServerProjections_aLiveRuleSetDoesNotWriteIntoTheRulesItWasSetFrom(t *testing.T) {
	srv := newInternalTestServer(t)
	rules := map[string]*config.ProjectionConfig{"getData": {Alias: "fetch"}}

	srv.projections.setServer("svc", rules)
	srv.projections.set("svc", "listItems", &config.ProjectionConfig{})

	if len(rules) != 1 || rules["listItems"] != nil {
		t.Errorf("the rules set = %v, want only getData: a live set_projection wrote into them", rules)
	}
}

func TestServerProjections_clearingTheLastRuleLeavesTheServerWithNoRules(t *testing.T) {
	srv := newInternalTestServer(t)
	srv.projections.setServer("svc", map[string]*config.ProjectionConfig{"getData": {Alias: "fetch"}})

	srv.projections.set("svc", "getData", nil)

	if srv.projections.has("svc") {
		t.Errorf("svc has rules %v after its last one was cleared, want none", srv.projections.snapshot("svc"))
	}
	if srv.projections.setServer("svc", nil) {
		t.Error("setting no rules after the last was cleared reported a change, as a file with no projections would")
	}
}
