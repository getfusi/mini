//go:build test

package server_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/server"
	"github.com/getfusi/mini/internal/skills"
	"github.com/getfusi/mini/internal/transport"
	"github.com/getfusi/mini/internal/transport/transporttest"
)

const configureServerURI = "skill://configure-server/SKILL.md"

type skillEntry struct {
	URI         string            `json:"uri"`
	Frontmatter map[string]string `json:"frontmatter"`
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
		caps := decodeResult[transport.DiscoverResult](t, responses[1]).Capabilities
		if _, declared := caps.Extensions["io.modelcontextprotocol/skills"]; !declared || caps.Resources == nil {
			t.Errorf("capabilities = %s, want resources and io.modelcontextprotocol/skills", responses[1].Result)
		}
	})
	listed := decodeResult[struct{ Skills []skillEntry }](t, responses[2]).Skills
	t.Run("list offers configure-server with its frontmatter and a one-file manifest", func(t *testing.T) {
		requireConfigureServerEntry(t, listed)
	})
	t.Run("get returns the listed entry", func(t *testing.T) {
		got := decodeResult[struct{ Skill skillEntry }](t, responses[3]).Skill
		if len(listed) == 1 && string(mustJSON(t, got)) != string(mustJSON(t, listed[0])) {
			t.Errorf("skills/get = %+v, want the listed entry %+v", got, listed[0])
		}
	})
	t.Run("read serves bytes that match the manifest", func(t *testing.T) {
		if len(listed) == 1 {
			requireContentMatchesManifest(t, decodeResult[skillFileContents](t, responses[4]), listed[0])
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

func requireConfigureServerEntry(t *testing.T, listed []skillEntry) {
	t.Helper()
	skill, _, err := skills.GetByURI(configureServerURI)
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 1 || listed[0].URI != configureServerURI || len(listed[0].Resources) != 1 ||
		listed[0].Resources[0].URI != configureServerURI {
		t.Fatalf("skills/list = %+v, want configure-server with SKILL.md as its only file", listed)
	}
	if fm := listed[0].Frontmatter; fm["name"] != "configure-server" || fm["description"] != skill.Description {
		t.Errorf("frontmatter = %v, want SKILL.md's name and description", fm)
	}
}

func requireContentMatchesManifest(t *testing.T, read skillFileContents, entry skillEntry) {
	t.Helper()
	if len(read.Contents) != 1 || read.Contents[0].URI != entry.URI || read.Contents[0].MimeType != "text/markdown" {
		t.Fatalf("resources/read contents = %+v, want one markdown file at %s", read.Contents, entry.URI)
	}
	text := read.Contents[0].Text
	sum := sha256.Sum256([]byte(text))
	file := entry.Resources[0]
	if "sha256:"+hex.EncodeToString(sum[:]) != file.Digest || len(text) != file.Size {
		t.Errorf("served %d bytes, digest %x; manifest says %d bytes, %s", len(text), sum, file.Size, file.Digest)
	}
	if !strings.HasPrefix(
		text,
		"---\nname: configure-server\ndescription: "+entry.Frontmatter["description"]+"\n---\n",
	) {
		t.Errorf("SKILL.md starts %.120q, want the listed frontmatter", text)
	}
}

func TestSkillsUnknownURIFailsWithInvalidParams(t *testing.T) {
	cases := map[string]map[string]any{
		"unknown skill":       {"uri": "skill://nope/SKILL.md"},
		"path outside skills": {"uri": "skill://configure-server/../../config.yaml"},
		"file not in a skill": {"uri": "skill://configure-server/references/x.md"},
		"bare name":           {"uri": "configure-server"},
		"missing uri":         {},
	}
	for name, params := range cases {
		for _, method := range []string{"skills/get", "resources/read"} {
			t.Run(name+" "+method, func(t *testing.T) {
				resp := serve(t, newTestServer(t, server.Params{}), rpc(method, params))
				if got := rpcErrorCode(resp); got != transport.CodeInvalidParams {
					t.Fatalf("error code = %v, want %d (%v)", got, transport.CodeInvalidParams, resp)
				}
			})
		}
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
