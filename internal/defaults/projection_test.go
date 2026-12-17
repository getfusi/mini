package defaults_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/getfusi/mini/internal/config"
	minidefaults "github.com/getfusi/mini/internal/defaults"
	"github.com/getfusi/mini/internal/projection"
	"github.com/getfusi/mini/internal/testutil"
	"github.com/getfusi/mini/internal/toolresult"
)

func TestBundledProjectionsPreserveFixtureShape(t *testing.T) {
	for _, tc := range projectionFixtureCases {
		t.Run(tc.server+"/"+tc.tool, func(t *testing.T) {
			assertFixtureShape(t, tc)
		})
	}
}

type projectionFixtureCase struct {
	server, tool string
	requiredKeys []string
}

var projectionFixtureCases = []projectionFixtureCase{
	{server: "github", tool: "list_pull_requests", requiredKeys: []string{"number", "title", "state"}},
	{server: "github", tool: "get_commit", requiredKeys: []string{"sha", "commit"}},
	{server: "github", tool: "list_commits", requiredKeys: []string{"sha", "commit"}},
	{server: "github", tool: "search_repositories", requiredKeys: []string{"total_count", "items"}},
	{server: "github", tool: "issue_read", requiredKeys: []string{"number", "title", "body"}},
	{server: "github", tool: "pull_request_read", requiredKeys: []string{"number", "title", "body"}},
}

func assertFixtureShape(t *testing.T, tc projectionFixtureCase) {
	t.Helper()
	fixture := findProjectionFixture(t, tc.server, tc.tool)
	raw := testutil.ReadFile(t, fixture)
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		t.Fatalf("parse fixture: %v", err)
	}
	result := projection.Apply(value, loadBundledProjection(t, tc), defaultProjectionDefaults())
	fields := firstObject(t, result.Summary)
	for _, key := range tc.requiredKeys {
		if _, ok := fields[key]; !ok {
			t.Errorf("projected output is missing required field %q", key)
		}
	}
}

func findProjectionFixture(t *testing.T, server, tool string) string {
	t.Helper()
	_, source, _, _ := runtime.Caller(0)
	base := filepath.Join(filepath.Dir(source), "..", "..", "benchmarks", "fixtures", server)
	for _, suffix := range []string{".json", ".live.json"} {
		path := filepath.Join(base, tool+suffix)
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	t.Fatalf("missing fixture for %s/%s", server, tool)
	return ""
}

func loadBundledProjection(t *testing.T, tc projectionFixtureCase) *config.ProjectionConfig {
	t.Helper()
	data := minidefaults.ProjectionFor(tc.server)
	if data == nil {
		t.Fatalf("missing bundled projection for %q", tc.server)
	}
	var projections map[string]*config.ProjectionConfig
	if err := yaml.Unmarshal(data, &projections); err != nil {
		t.Fatalf("parse bundled projection for %q: %v", tc.server, err)
	}
	if rule := projections[tc.tool]; rule != nil {
		return rule
	}
	t.Fatalf("missing bundled projection rule for %s/%s", tc.server, tc.tool)
	return nil
}

func defaultProjectionDefaults() *projection.Defaults {
	cfg := config.DefaultConfig()
	return &projection.Defaults{
		StringLimit:        cfg.DefaultStringLimit,
		ContentFields:      cfg.ContentFields,
		AutoStripThreshold: cfg.AutoStripThreshold,
	}
}

func firstObject(t *testing.T, value any) map[string]any {
	t.Helper()
	switch typed := value.(type) {
	case map[string]any:
		if len(typed) == 0 {
			t.Fatal("projected output is empty")
		}
		return typed
	case []any:
		if len(typed) == 0 {
			t.Fatal("projected output is empty")
		}
		object, ok := typed[0].(map[string]any)
		if !ok || len(object) == 0 {
			t.Fatal("first projected item is not a nonempty object")
		}
		return object
	default:
		t.Fatalf("unexpected projected output type %T", value)
	}
	return nil
}

func TestPullRequestProjectionPreservesForkContext(t *testing.T) {
	value := decodeJSON(t, `{
		"number": 42, "body": "Review the fork's implementation",
		"user": {"login": "contributor", "id": 7, "profile_url": "https://github.com/contributor", "avatar_url": "https://example.test/avatar"},
		"head": {"ref": "feature", "sha": "abc123", "repo": {"full_name": "contributor/project", "description": "Experimental fork"}},
		"base": {"ref": "main", "sha": "def456", "repo": {"full_name": "upstream/project", "description": "Upstream project"}}
	}`)
	rule := loadBundledProjection(t, projectionFixtureCase{server: "github", tool: "pull_request_read"})
	result := projection.Apply(value, rule, defaultProjectionDefaults())
	want := firstObject(t, value)
	delete(want["user"].(map[string]any), "avatar_url")
	if !reflect.DeepEqual(result.Summary, want) {
		t.Fatalf("fork context changed: got %#v, want %#v", result.Summary, want)
	}
	if !reflect.DeepEqual(result.ExcludedKeys, []string{".user.avatar_url"}) {
		t.Fatalf("excluded paths = %v", result.ExcludedKeys)
	}
}

func TestBundledProjectionsPreserveRequestedCollections(t *testing.T) {
	for _, tc := range projectionFixtureCases {
		t.Run(tc.server+"/"+tc.tool, func(t *testing.T) {
			value := populatedProjectionCollections()
			rule := loadBundledProjection(t, tc)
			result := projection.Apply(value, rule, defaultProjectionDefaults())
			if !reflect.DeepEqual(result.Summary, value) {
				t.Fatalf(
					"requested collection was trimmed: truncated=%v excluded=%v",
					result.Truncated,
					result.ExcludedKeys,
				)
			}
		})
	}
}

func populatedProjectionCollections() map[string]any {
	values := make([]any, 60)
	for i := range values {
		values[i] = map[string]any{"id": i, "name": "useful context"}
	}
	return map[string]any{
		"items": values, "files": values, "labels": values,
		"topics": values, "text_matches": values,
	}
}

func TestGitHubSearchProjectionKeepsLinksAndDropsUnusableMetadata(t *testing.T) {
	for _, tool := range []string{"search_issues", "search_pull_requests"} {
		t.Run(tool, func(t *testing.T) {
			rule := loadBundledProjection(t, projectionFixtureCase{server: "github", tool: tool})
			result := projection.Apply(searchResultWithRESTMetadata(t), rule, defaultProjectionDefaults())
			if !reflect.DeepEqual(result.Summary, searchResultWithoutUnusableMetadata(t)) {
				t.Fatalf("got %#v\nexcluded %v", result.Summary, result.ExcludedKeys)
			}
		})
	}
}

func searchResultWithRESTMetadata(t *testing.T) any {
	t.Helper()
	return decodeJSON(t, `{"total_count": 1, "items": [{
		"number": 7, "title": "Leak", "body": "steps", "node_id": "PR_x",
		"url": "https://api.github.com/repos/o/r/issues/7",
		"html_url": "https://github.com/o/r/pull/7",
		"comments_url": "https://api.github.com/repos/o/r/issues/7/comments",
		"labels_url": "https://api.github.com/repos/o/r/issues/7/labels{/name}",
		"user": {"login": "copilot", "id": 9, "type": "Bot", "html_url": "https://github.com/apps/copilot",
			"url": "https://api.github.com/users/copilot", "node_id": "U_x", "avatar_url": "https://avatars.example/9",
			"gravatar_id": "", "site_admin": false, "user_view_type": "public",
			"following_url": "https://api.github.com/users/copilot/following{/other_user}"},
		"assignees": [{"login": "dev", "html_url": "https://github.com/dev",
			"starred_url": "https://api.github.com/users/dev/starred{/owner}{/repo}"}],
		"labels": [{"id": 3, "name": "bug", "description": "Broken", "color": "d73a4a", "default": true,
			"url": "https://api.github.com/repos/o/r/labels/bug", "node_id": "LA_x"}],
		"reactions": {"total_count": 2, "+1": 2, "url": "https://api.github.com/repos/o/r/issues/7/reactions"}
	}]}`)
}

func searchResultWithoutUnusableMetadata(t *testing.T) any {
	t.Helper()
	return decodeJSON(t, `{"total_count": 1, "items": [{
		"number": 7, "title": "Leak", "body": "steps",
		"url": "https://api.github.com/repos/o/r/issues/7",
		"html_url": "https://github.com/o/r/pull/7",
		"comments_url": "https://api.github.com/repos/o/r/issues/7/comments",
		"user": {"login": "copilot", "id": 9, "type": "Bot", "html_url": "https://github.com/apps/copilot",
			"url": "https://api.github.com/users/copilot"},
		"assignees": [{"login": "dev", "html_url": "https://github.com/dev"}],
		"labels": [{"id": 3, "name": "bug", "description": "Broken",
			"url": "https://api.github.com/repos/o/r/labels/bug"}],
		"reactions": {"total_count": 2, "+1": 2, "url": "https://api.github.com/repos/o/r/issues/7/reactions"}
	}]}`)
}

func TestBundledProjectionsKeepWholeDocumentsPastTheDefaultLimit(t *testing.T) {
	for _, tc := range []struct {
		server, tool, shape string
		chars               int
	}{
		{server: "github", tool: "issue_read", shape: `{"body": %q}`, chars: 25000},
		{server: "slack", tool: "slack_read_channel", shape: `{"messages": %q}`, chars: 25000},
		{server: "atlassian", tool: "getConfluenceContent", shape: `{"data": {"body": {"value": %q}}}`, chars: 25000},
		{server: "atlassian", tool: "getJiraIssue", shape: `{"fields": {"description": %q}}`, chars: 25000},
		{server: "linear", tool: "get_issue", shape: `{"description": %q}`, chars: 25000},
		{server: "linear", tool: "save_issue", shape: `{"description": %q}`, chars: 25000},
		{server: "linear", tool: "get_document", shape: `{"content": %q}`, chars: 25000},
		{server: "linear", tool: "save_document", shape: `{"content": %q}`, chars: 25000},
		{server: "linear", tool: "get_project", shape: `{"description": %q}`, chars: 25000},
		{server: "linear", tool: "save_project", shape: `{"description": %q}`, chars: 25000},
		{server: "slack", tool: "slack_list_channel_members", shape: `{"members": %q}`, chars: 25000},
		{server: "slack", tool: "slack_search_emojis", shape: `{"results": %q}`, chars: 25000},
		{server: "github", tool: "pull_request_read", shape: `{"diff": %q}`, chars: 25000},
		{server: "atlassian", tool: "executeRead", shape: `{"data": {"body": %q}}`, chars: 40000},
	} {
		t.Run(tc.server+"/"+tc.tool, func(t *testing.T) {
			value := decodeJSON(t, fmt.Sprintf(tc.shape, strings.Repeat("x", tc.chars)))
			rule := loadBundledProjection(t, projectionFixtureCase{server: tc.server, tool: tc.tool})
			if result := projection.Apply(value, rule, defaultProjectionDefaults()); len(result.Truncated) > 0 {
				t.Fatalf("a %d-char document was truncated: %v", tc.chars, result.Truncated)
			}
		})
	}
}

func decodeJSON(t *testing.T, text string) any {
	t.Helper()
	var value any
	if err := json.Unmarshal([]byte(text), &value); err != nil {
		t.Fatal(err)
	}
	return value
}

func TestPullRequestDiffArrivesWholeUpToTheLimitAndIsCutBeyondIt(t *testing.T) {
	for _, tc := range []struct {
		name             string
		chars            int
		minKept, maxKept int
	}{
		{name: "past the default limit", chars: 12000, minKept: 12000, maxKept: 12000},
		// The engine cuts at a word or sentence boundary at or before the limit, so the kept length is not exact.
		{name: "beyond the diff limit", chars: 30000, minKept: 24000, maxKept: 25000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			diff := syntheticDiff(tc.chars)
			result := shapeHostedPullRequestDiff(t, diff)
			mirror := decodeJSON(t, result.textMirror).(map[string]any)
			for name, diff := range map[string]any{"structuredContent": result.structured["diff"], "text mirror": mirror["diff"]} {
				if got := len(diff.(string)); got < tc.minKept || got > tc.maxKept {
					t.Errorf("%s diff = %d chars, want %d to %d", name, got, tc.minKept, tc.maxKept)
				}
			}
		})
	}
}

func syntheticDiff(chars int) string {
	line := "+added line in example.com/widgets/render.go\n"
	header := "diff --git a/render.go b/render.go\n"
	return (header + strings.Repeat(line, chars/len(line)+1))[:chars]
}

type shapedDiff struct {
	structured map[string]any
	textMirror string
}

type discardingWriter struct{}

func (discardingWriter) WriteRaw([]byte) (string, error) { return "1750830563123", nil }

func shapeHostedPullRequestDiff(t *testing.T, diff string) shapedDiff {
	t.Helper()
	payload := map[string]any{"diff": diff}
	mirror, _ := json.Marshal(payload)
	raw, _ := json.Marshal(map[string]any{
		"structuredContent": payload,
		"content":           []any{map[string]any{"type": "text", "text": string(mirror)}},
	})
	rule := loadBundledProjection(t, projectionFixtureCase{server: "github", tool: "pull_request_read"})
	shaped, err := toolresult.Shape(toolresult.ShapeParams{
		Raw: raw, Projection: rule, Defaults: defaultProjectionDefaults(), Writer: discardingWriter{},
	})
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Structured map[string]any `json:"structuredContent"`
		Content    []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(shaped.Raw, &out); err != nil {
		t.Fatal(err)
	}
	return shapedDiff{structured: out.Structured, textMirror: out.Content[0].Text}
}

func TestAvatarExcludesKeepTheAccountIdentity(t *testing.T) {
	account := `{"login": "octo-dev", "id": 11, "html_url": "https://example.com/octo-dev", "avatar_url": "https://example.com/a.png"}`
	for _, tc := range []struct {
		tool, response string
		wantExcluded   []string
	}{
		{
			tool:     "search_commits",
			response: `{"total_count": 1, "items": [{"sha": "abc123", "author": ` + account + `, "committer": ` + account + `}]}`,
			wantExcluded: []string{
				".items[].author.avatar_url", ".items[].committer.avatar_url",
			},
		},
		{
			tool: "actions_list",
			response: `{"total_count": 1, "workflow_runs": {"total_count": 1, "workflow_runs": [` +
				`{"id": 5, "actor": ` + account + `, "triggering_actor": ` + account + `}]}}`,
			wantExcluded: []string{
				".workflow_runs.workflow_runs[].actor.avatar_url",
				".workflow_runs.workflow_runs[].triggering_actor.avatar_url",
			},
		},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			rule := loadBundledProjection(t, projectionFixtureCase{server: "github", tool: tc.tool})
			result := projection.Apply(decodeJSON(t, tc.response), rule, defaultProjectionDefaults())
			if !slices.Equal(result.ExcludedKeys, tc.wantExcluded) {
				t.Fatalf("excluded = %v, want %v", result.ExcludedKeys, tc.wantExcluded)
			}
			if strings.Contains(fmt.Sprint(result.Summary), "avatar_url") {
				t.Errorf("avatar_url survived: %v", result.Summary)
			}
			if got := strings.Count(
				fmt.Sprint(result.Summary),
				"html_url:https://example.com/octo-dev id:11 login:octo-dev",
			); got != 2 {
				t.Errorf("identity fields kept %d times, want 2: %v", got, result.Summary)
			}
		})
	}
}

func TestActionsListLeavesOtherMethodShapesUntouched(t *testing.T) {
	jobs := decodeJSON(t, `{"total_count": 1, "jobs": [{"id": 9, "name": "build", "status": "completed",
		"runner_name": "example-runner", "steps": [{"name": "checkout", "number": 1}]}]}`)
	rule := loadBundledProjection(t, projectionFixtureCase{server: "github", tool: "actions_list"})
	result := projection.Apply(jobs, rule, defaultProjectionDefaults())
	if !reflect.DeepEqual(result.Summary, jobs) || len(result.ExcludedKeys) != 0 {
		t.Fatalf("jobs list changed: %#v excluded %v", result.Summary, result.ExcludedKeys)
	}
}
