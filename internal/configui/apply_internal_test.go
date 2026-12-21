//go:build test

package configui

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
)

func TestApply_savesTheListAndRepliesWithTheServerAfterIt(t *testing.T) {
	p := newPage(t)
	token := p.redeem(p.open("svc"))

	status, body := p.do(request{
		method: http.MethodPost,
		path:   "/api/apply",
		body:   `{"new_tools":"visible","listed":["drop","gone"],"loaded":{"new_tools":"visible","listed":[]}}`,
		edit:   bearer(token),
	})

	var view ServerView
	if err := json.Unmarshal(body, &view); status != http.StatusOK || err != nil ||
		!slices.Equal(view.Listed, []string{"drop", "gone"}) || len(view.Tools) != 2 {
		t.Errorf("POST /api/apply = %d %s, want the server's view with the list applied", status, body)
	}
}

func TestApply_savesTheSessionsServerWhateverTheRequestNames(t *testing.T) {
	p := newPage(t)
	token := p.redeem(p.open("svc"))

	status, body := p.do(request{
		method: http.MethodPost,
		path:   "/api/apply?server=other",
		body:   `{"new_tools":"visible","listed":["drop"],"server":"other","loaded":{"new_tools":"visible","listed":[]}}`,
		edit:   bearer(token),
	})

	other, _ := p.m.backend.Server("other")
	var view ServerView
	err := json.Unmarshal(body, &view)
	if status != http.StatusOK || err != nil || view.Name != "svc" || len(view.Listed) != 1 || other.Listed != nil {
		t.Errorf("POST /api/apply naming other = %d %s (other's list %v), want svc saved and other untouched",
			status, body, other.Listed)
	}
}

func TestApply_aFileMiniCantRewriteSaysWhichAndWhy(t *testing.T) {
	p := newPage(t)
	token := p.redeem(p.open("locked"))

	status, body := p.do(request{
		method: http.MethodPost,
		path:   "/api/apply",
		body:   `{"new_tools":"visible","listed":["a"],"loaded":{"new_tools":"visible","listed":[]}}`,
		edit:   bearer(token),
	})

	if status != http.StatusUnprocessableEntity || !strings.Contains(string(body), `"cannot_save"`) ||
		!strings.Contains(string(body), "locked.yaml") {
		t.Errorf("POST /api/apply = %d %s, want 422 cannot_save naming the file", status, body)
	}
}

func TestApply_aFileChangedSinceTheLoadIsAConflictTheClientCanTell(t *testing.T) {
	p := newPage(t)
	token := p.redeem(p.open("stale"))

	status, body := p.do(request{
		method: http.MethodPost,
		path:   "/api/apply",
		body:   `{"new_tools":"visible","listed":["a"],"loaded":{"new_tools":"visible","listed":[]}}`,
		edit:   bearer(token),
	})

	if status != http.StatusConflict || !strings.Contains(string(body), `"changed_since_load"`) ||
		!strings.Contains(string(body), "stale's tool settings changed outside this page") {
		t.Errorf("POST /api/apply = %d %s, want 409 changed_since_load naming the server", status, body)
	}
}

func TestApply_aBodyWithoutTheListChangesNothing(t *testing.T) {
	for _, body := range []string{
		`{}`, `{"new_tools":"visible"}`, `{"new_tools":"visible","listed":null}`, `{"listed":[]}`, `{"new_tools":"off","listed":[]}`,
		`{"new_tools":"visible","listed":[]}`, `{"new_tools":"visible","listed":[],"loaded":{"new_tools":"visible"}}`,
	} {
		p := newPage(t)
		token := p.redeem(p.open("svc"))

		status, _ := p.do(
			request{method: http.MethodPost, path: "/api/apply", body: body, edit: bearer(token)},
		)

		if status != http.StatusBadRequest {
			t.Errorf("POST /api/apply %s = %d, want 400 rather than showing every tool", body, status)
		}
	}
}
