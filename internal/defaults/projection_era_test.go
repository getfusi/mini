package defaults_test

import (
	"encoding/json"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/getfusi/mini/internal/config"
	minidefaults "github.com/getfusi/mini/internal/defaults"
	"github.com/getfusi/mini/internal/projection"
	"github.com/getfusi/mini/internal/testutil"
)

// The fixtures are what mini projects from api.githubcopilot.com/mcp (structuredContent under 2026-07-28, the text
// content under 2025-11-25), captured from public repositories on 2026-11-27. A default that stops matching after a
// server change fails here instead of silently costing more tokens.
var githubEraCases = []struct {
	tool     string
	modern   []string
	legacy   []string
	legacyOf []string // legacy matches checked by membership, where the full list is the rule itself
}{
	{tool: "list_issues"},
	{tool: "issue_read"},
	{tool: "search_code"},
	{tool: "search_repositories"},
	{tool: "list_pull_requests", modern: []string{".[].user.avatar_url"}, legacy: []string{".[].user.avatar_url"}},
	{tool: "pull_request_read", modern: []string{".user.avatar_url"}, legacy: []string{".user.avatar_url"}},
	{
		tool:   "list_commits",
		modern: []string{".[].author.avatar_url", ".[].committer.avatar_url"},
		legacy: []string{".[].author.avatar_url", ".[].committer.avatar_url"},
	},
	{
		tool:   "get_commit",
		modern: []string{".author.avatar_url", ".committer.avatar_url"},
		legacy: []string{".author.avatar_url", ".committer.avatar_url"},
	},
	{tool: "search_issues", modern: []string{".items[].user.avatar_url"}, legacyOf: legacySearchMatches},
	{tool: "search_pull_requests", modern: []string{".items[].user.avatar_url"}, legacyOf: legacySearchMatches},
}

var legacySearchMatches = []string{
	".items[].node_id", ".items[].labels_url", ".items[].labels[].color",
	".items[].user.avatar_url", ".items[].user.following_url", ".items[].user.gravatar_id", ".items[].user.node_id",
}

func TestGitHubProjectionsMatchWhatEachProtocolEraReturns(t *testing.T) {
	for _, tc := range githubEraCases {
		t.Run(tc.tool+"/modern", func(t *testing.T) {
			assertExcluded(t, excludedFromEraFixture(t, tc.tool, "modern"), tc.modern)
		})
		t.Run(tc.tool+"/legacy", func(t *testing.T) {
			got := excludedFromEraFixture(t, tc.tool, "legacy")
			if tc.legacyOf == nil {
				assertExcluded(t, got, tc.legacy)
				return
			}
			for _, path := range tc.legacyOf {
				if !slices.Contains(got, path) {
					t.Errorf("legacy result no longer has %s excluded; matched %v", path, got)
				}
			}
		})
	}
}

func excludedFromEraFixture(t *testing.T, tool, era string) []string {
	t.Helper()
	_, source, _, _ := runtime.Caller(0)
	path := filepath.Join(
		filepath.Dir(source),
		"..",
		"..",
		"benchmarks",
		"fixtures",
		"github",
		"eras",
		era,
		tool+".json",
	)
	var value any
	if err := json.Unmarshal(testutil.ReadFile(t, path), &value); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	return projection.Apply(
		projection.Params{Value: value, Config: bundledGitHubRules(t)[tool], Defaults: defaultProjectionDefaults()},
	).ExcludedKeys
}

// A tool without a rule gets a nil one, as it does in mini, so only the global string limit applies.
func bundledGitHubRules(t *testing.T) map[string]*config.ProjectionConfig {
	t.Helper()
	var rules map[string]*config.ProjectionConfig
	if err := yaml.Unmarshal(minidefaults.ProjectionFor("github"), &rules); err != nil {
		t.Fatalf("parse bundled github projection: %v", err)
	}
	return rules
}

func assertExcluded(t *testing.T, got, want []string) {
	t.Helper()
	if len(got) == 0 && len(want) == 0 {
		return
	}
	if !slices.Equal(got, want) {
		t.Errorf("excluded paths = %v, want %v", got, want)
	}
}
