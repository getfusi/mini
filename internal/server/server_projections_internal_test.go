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

	srv.projections.setAll("svc", rules)
	srv.projections.set("svc", "listItems", &config.ProjectionConfig{})

	if len(rules) != 1 || rules["listItems"] != nil {
		t.Errorf("the rules set = %v, want only getData: a live set_projection wrote into them", rules)
	}
}
