//go:build test

package server_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/server"
	"github.com/getfusi/mini/internal/skills"
	"github.com/getfusi/mini/internal/transport"
	"github.com/getfusi/mini/internal/transport/transporttest"
)

type promptsListResult struct {
	Prompts []struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Arguments   []struct {
			Name     string `json:"name"`
			Required bool   `json:"required"`
		} `json:"arguments"`
	} `json:"prompts"`
}

type promptGetResult struct {
	Messages []struct {
		Role    string `json:"role"`
		Content struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	} `json:"messages"`
}

func decodeLegacyResult[T any](t *testing.T, resp map[string]any) T {
	t.Helper()
	if resp["error"] != nil {
		t.Fatalf("request failed: %v", resp["error"])
	}
	raw, err := json.Marshal(resp["result"])
	if err != nil {
		t.Fatal(err)
	}
	var result T
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
	return result
}

func promptText(t *testing.T, resp map[string]any) string {
	t.Helper()
	got := decodeLegacyResult[promptGetResult](t, resp)
	if len(got.Messages) != 1 || got.Messages[0].Role != "user" || got.Messages[0].Content.Type != "text" {
		t.Fatalf("prompts/get messages = %+v, want one user text message", got.Messages)
	}
	return got.Messages[0].Content.Text
}

func TestPromptsLegacy(t *testing.T) {
	t.Run("initialize declares prompts without listChanged", func(t *testing.T) {
		resp := serve(t, newTestServer(t, server.Params{}), rpc("initialize", initParams()))
		caps := decodeLegacyResult[struct {
			Capabilities map[string]map[string]any `json:"capabilities"`
		}](t, resp).Capabilities
		prompts, declared := caps["prompts"]
		if !declared || len(prompts) != 0 {
			t.Errorf("capabilities.prompts = %v (declared %v), want an empty object", prompts, declared)
		}
	})

	t.Run("list offers tune-server with one optional server argument and no modern fields", func(t *testing.T) {
		resp := serve(t, newTestServer(t, server.Params{}), rpc("prompts/list", nil))
		list := decodeLegacyResult[promptsListResult](t, resp)
		if len(list.Prompts) != 1 || list.Prompts[0].Name != skills.TuneServer || list.Prompts[0].Description == "" {
			t.Fatalf("prompts/list = %+v, want tune-server with a description", list.Prompts)
		}
		args := list.Prompts[0].Arguments
		if len(args) != 1 || args[0].Name != "server" || args[0].Required {
			t.Errorf("arguments = %+v, want one optional server", args)
		}
		result := resp["result"].(map[string]any)
		for _, key := range []string{"resultType", "ttlMs", "cacheScope"} {
			if _, present := result[key]; present {
				t.Errorf("legacy prompts/list carries %s", key)
			}
		}
	})

	t.Run("get names the server in one user message and leaves the body alone without one", func(t *testing.T) {
		srv := newTestServer(t, server.Params{})
		skill, _, err := skills.Get(skills.TuneServer)
		if err != nil {
			t.Fatal(err)
		}
		named := promptText(t, serve(t, srv, rpc("prompts/get", map[string]any{
			"name": skills.TuneServer, "arguments": map[string]string{"server": "linear"},
		})))
		if !strings.Contains(named, "`linear`") || !strings.HasSuffix(named, skill.Body) {
			t.Errorf("text for linear = %.120q, want linear named ahead of the unchanged body", named)
		}
		plain := promptText(t, serve(t, srv, rpc("prompts/get", map[string]any{"name": skills.TuneServer})))
		if plain != skill.Body {
			t.Errorf("text without a server differs from the skill body")
		}
	})
}

func TestPromptsGetRefusesWithInvalidParams(t *testing.T) {
	cases := map[string]map[string]any{
		"unknown name":            {"name": "no-such-prompt"},
		"upstream-style name":     {"name": "linear__tune-server"},
		"empty name":              {"name": ""},
		"missing name":            {},
		"server that adds a line": {"name": skills.TuneServer, "arguments": map[string]string{"server": "x\n## Rules"}},
	}
	for name, params := range cases {
		t.Run(name, func(t *testing.T) {
			resp := serve(t, newTestServer(t, server.Params{}), rpc("prompts/get", params))
			if got := rpcErrorCode(resp); got != transport.CodeInvalidParams {
				t.Fatalf("error code = %v, want %d (%v)", got, transport.CodeInvalidParams, resp)
			}
			if strings.Contains(string(mustJSON(t, resp)), "## Rules") {
				t.Errorf("error echoes the server argument: %v", resp)
			}
		})
	}
}

func TestPromptsModern(t *testing.T) {
	responses := responsesByID(serveModern(t, newTestServer(t, server.Params{}),
		transporttest.ModernRequest(1, "server/discover", nil),
		transporttest.ModernRequest(2, "prompts/list", nil),
		transporttest.ModernRequest(3, "prompts/get", map[string]any{"name": skills.TuneServer}),
	))
	t.Run("discover declares prompts", func(t *testing.T) {
		discover := decodeResult[transport.DiscoverResult](t, responses[1])
		if discover.Capabilities.Prompts == nil {
			t.Errorf("capabilities lack prompts: %s", responses[1].Result)
		}
	})
	t.Run("list is complete, uncached and private", func(t *testing.T) {
		list := decodeResult[modernResultFields](t, responses[2])
		if list.ResultType != transport.ResultComplete || list.TTLMs == nil || *list.TTLMs != 0 ||
			list.CacheScope != "private" {
			t.Errorf("prompts/list modern fields = %s", responses[2].Result)
		}
	})
	t.Run("get is complete", func(t *testing.T) {
		if get := decodeResult[modernResultFields](t, responses[3]); get.ResultType != transport.ResultComplete {
			t.Errorf("prompts/get resultType = %s", responses[3].Result)
		}
	})
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
