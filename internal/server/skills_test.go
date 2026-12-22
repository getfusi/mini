//go:build test

package server_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/getfusi/mini/internal/server"
	"github.com/getfusi/mini/internal/transport"
	"github.com/getfusi/mini/internal/transport/transporttest"
)

const configureServerURI = "skill://configure-server/SKILL.md"

type skillEntry struct {
	URI         string         `json:"uri"`
	Frontmatter map[string]any `json:"frontmatter"`
	Resources   []struct {
		URI    string `json:"uri"`
		Digest string `json:"digest"`
		Size   int    `json:"size"`
	} `json:"resources"`
}

type skillFileContents struct {
	Contents []struct {
		URI      string `json:"uri"`
		MimeType string `json:"mimeType"`
		Text     string `json:"text"`
	} `json:"contents"`
}

func TestSkillsModern(t *testing.T) {
	responses := responsesByID(serveModern(t, newTestServer(t, server.Params{}),
		transporttest.ModernRequest(1, "server/discover", nil),
		transporttest.ModernRequest(2, "skills/list", nil),
		transporttest.ModernRequest(3, "skills/get", map[string]any{"uri": configureServerURI}),
		transporttest.ModernRequest(4, "resources/read", map[string]any{"uri": configureServerURI}),
		transporttest.ModernRequest(5, "resources/list", nil),
	))
	t.Run("discover declares resources and the skills extension", func(t *testing.T) {
		caps := decodeResult[struct{ Capabilities map[string]json.RawMessage }](t, responses[1]).Capabilities
		if got := string(caps["resources"]); got != `{}` {
			t.Errorf("capabilities.resources = %s, want {}, with no subscribe or listChanged", got)
		}
		if got := string(caps["extensions"]); got != `{"io.modelcontextprotocol/skills":{}}` {
			t.Errorf("capabilities.extensions = %s, want io.modelcontextprotocol/skills set to {}", got)
		}
	})
	entry := listedConfigureServer(t, responses[2])
	t.Run("get returns the listed entry", func(t *testing.T) {
		got := decodeResult[struct{ Skill skillEntry }](t, responses[3]).Skill
		if mustMarshal(got) != mustMarshal(entry) {
			t.Errorf("skills/get = %+v, want the listed entry %+v", got, entry)
		}
	})
	t.Run("read serves the file the entry describes", func(t *testing.T) {
		text := readSkillFile(t, responses[4])
		requireTextMatchesManifest(t, text, entry)
		requireTextStartsWithFrontmatter(t, text, entry.Frontmatter)
	})
	t.Run("resources/list is an empty list", func(t *testing.T) {
		if got := decodeResult[struct{ Resources json.RawMessage }](t, responses[5]).Resources; string(got) != `[]` {
			t.Errorf("resources = %s, want []", got)
		}
	})
	t.Run("every result is complete with cache fields", func(t *testing.T) {
		for id := 2; id <= 5; id++ {
			fields := decodeResult[modernResultFields](t, responses[id])
			if fields.ResultType != transport.ResultComplete || fields.TTLMs == nil || fields.CacheScope == "" {
				t.Errorf("response %d = %s, want resultType, ttlMs and cacheScope", id, responses[id].Result)
			}
		}
	})
}

func listedConfigureServer(t *testing.T, response modernMessage) skillEntry {
	t.Helper()
	listed := decodeResult[struct{ Skills []skillEntry }](t, response).Skills
	i := slices.IndexFunc(listed, func(entry skillEntry) bool { return entry.URI == configureServerURI })
	if i < 0 || len(listed[i].Resources) != 1 || listed[i].Resources[0].URI != configureServerURI {
		t.Fatalf("skills/list = %+v, want configure-server with SKILL.md as its only file", listed)
	}
	return listed[i]
}

func readSkillFile(t *testing.T, response modernMessage) string {
	t.Helper()
	contents := decodeResult[skillFileContents](t, response).Contents
	if len(contents) != 1 {
		t.Fatalf("resources/read returned %d contents, want 1", len(contents))
	}
	if got := contents[0]; got.URI != configureServerURI || got.MimeType != "text/markdown" {
		t.Errorf(
			"resources/read returned %q as %q, want %q as text/markdown",
			got.URI,
			got.MimeType,
			configureServerURI,
		)
	}
	return contents[0].Text
}

func requireTextMatchesManifest(t *testing.T, text string, entry skillEntry) {
	t.Helper()
	sum := sha256.Sum256([]byte(text))
	file := entry.Resources[0]
	if "sha256:"+hex.EncodeToString(sum[:]) != file.Digest || len(text) != file.Size {
		t.Errorf("served %d bytes, digest %x; manifest says %d bytes, %s", len(text), sum, file.Size, file.Digest)
	}
}

func requireTextStartsWithFrontmatter(t *testing.T, text string, want map[string]any) {
	t.Helper()
	afterOpening, opened := strings.CutPrefix(text, "---\n")
	header, _, closed := strings.Cut(afterOpening, "\n---\n")
	if !opened || !closed {
		t.Fatalf("SKILL.md starts %.40q, want a frontmatter block between --- lines", text)
	}
	var got map[string]any
	if err := yaml.Unmarshal([]byte(header), &got); err != nil {
		t.Fatalf("parse SKILL.md frontmatter: %v", err)
	}
	if mustMarshal(got) != mustMarshal(want) {
		t.Errorf("skills/list frontmatter = %v, want every field of SKILL.md's: %v", want, got)
	}
}

func TestInitializeDoesNotAdvertiseSkills(t *testing.T) {
	resp := serve(t, newTestServer(t, server.Params{}), rpc("initialize", initParams()))
	caps := resp["result"].(map[string]any)["capabilities"].(map[string]any)
	for _, capability := range []string{"resources", "extensions"} {
		if got, advertised := caps[capability]; advertised {
			t.Errorf("initialize advertises %s = %v, want it only in server/discover", capability, got)
		}
	}
}

func TestSkillsBadURIFailsWithInvalidParams(t *testing.T) {
	cases := map[string]map[string]any{
		"unknown skill":       {"uri": "skill://nope/SKILL.md"},
		"path outside skills": {"uri": "skill://configure-server/../../config.yaml"},
		"file not in a skill": {"uri": "skill://configure-server/references/x.md"},
		"bare name":           {"uri": "configure-server"},
		"missing uri":         {},
		"uri not a string":    {"uri": 5},
	}
	for name, params := range cases {
		for _, method := range []string{"skills/get", "resources/read"} {
			t.Run(name+" "+method, func(t *testing.T) {
				resp := serve(t, newTestServer(t, server.Params{}), rpc(method, params))
				if got := rpcErrorCode(resp); got != transport.CodeInvalidParams {
					t.Fatalf("error = %v, want code %d", resp["error"], transport.CodeInvalidParams)
				}
			})
		}
	}
}
