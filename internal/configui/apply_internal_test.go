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
		path:   "/api/apply?server=svc",
		body:   `{"new_tools":"visible","listed":["drop","gone"]}`,
		edit:   bearer(token),
	})

	var view ServerView
	if err := json.Unmarshal(body, &view); status != http.StatusOK || err != nil ||
		!slices.Equal(view.Listed, []string{"drop", "gone"}) || len(view.Tools) != 2 {
		t.Errorf("POST /api/apply = %d %s, want the server's view with the list applied", status, body)
	}
}

func TestApply_refusesAServerOutsideTheSession(t *testing.T) {
	p := newPage(t)
	token := p.redeem(p.open("svc"))

	status, _ := p.do(request{
		method: http.MethodPost,
		path:   "/api/apply?server=other",
		body:   `{"new_tools":"visible","listed":[]}`,
		edit:   bearer(token),
	})

	if status != http.StatusNotFound {
		t.Errorf("POST /api/apply for another server = %d, want 404", status)
	}
}

func TestApply_aFileMiniCantRewriteSaysWhichAndWhy(t *testing.T) {
	p := newPage(t)
	token := p.redeem(p.open("locked"))

	status, body := p.do(request{
		method: http.MethodPost,
		path:   "/api/apply?server=locked",
		body:   `{"new_tools":"visible","listed":["a"]}`,
		edit:   bearer(token),
	})

	if status != http.StatusUnprocessableEntity || !strings.Contains(string(body), `"cannot_save"`) ||
		!strings.Contains(string(body), "locked.yaml") {
		t.Errorf("POST /api/apply = %d %s, want 422 cannot_save naming the file", status, body)
	}
}

func TestApply_aBodyWithoutTheListChangesNothing(t *testing.T) {
	for _, body := range []string{`{}`, `{"new_tools":"visible"}`, `{"new_tools":"visible","listed":null}`, `{"listed":[]}`, `{"new_tools":"off","listed":[]}`} {
		p := newPage(t)
		token := p.redeem(p.open("svc"))

		status, _ := p.do(
			request{method: http.MethodPost, path: "/api/apply?server=svc", body: body, edit: bearer(token)},
		)

		if status != http.StatusBadRequest {
			t.Errorf("POST /api/apply %s = %d, want 400 rather than showing every tool", body, status)
		}
	}
}
