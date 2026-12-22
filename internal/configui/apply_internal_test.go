//go:build test

package configui

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestApply_savesTheChangesAndRepliesWithTheServerAfterIt(t *testing.T) {
	p := newPage(t)
	token := p.redeem(p.open("svc"))

	status, body := p.do(request{
		method: http.MethodPost,
		path:   "/api/apply",
		body:   `{"new_tools":"disabled","tools":{"drop":"enabled"},"loaded":{"new_tools":"enabled","tools":{}}}`,
		edit:   bearer(token),
	})

	var view ServerView
	if err := json.Unmarshal(body, &view); status != http.StatusOK || err != nil ||
		view.Permissions.NewTools != "disabled" || !view.Permissions.Enables("drop") || len(view.Tools) != 2 {
		t.Errorf("POST /api/apply = %d %s, want the server's view with the changes made", status, body)
	}
}

func TestApply_savesTheSessionsServerWhateverTheRequestNames(t *testing.T) {
	p := newPage(t)
	token := p.redeem(p.open("svc"))

	status, body := p.do(request{
		method: http.MethodPost,
		path:   "/api/apply?server=other",
		body:   `{"tools":{"drop":"disabled"},"server":"other","loaded":{"new_tools":"enabled","tools":{}}}`,
		edit:   bearer(token),
	})

	other, _ := p.m.backend.Server("other")
	var view ServerView
	err := json.Unmarshal(body, &view)
	if status != http.StatusOK || err != nil || view.Name != "svc" || view.Permissions.Enables("drop") ||
		!other.Permissions.Enables("drop") {
		t.Errorf("POST /api/apply naming other = %d %s (other's permissions %+v), want svc saved and other untouched",
			status, body, other.Permissions)
	}
}

func TestApply_aRefusedSaveTellsTheClientAndTheUserWhy(t *testing.T) {
	cases := map[string]struct {
		status        int
		code, message string
	}{
		"locked": {http.StatusUnprocessableEntity, "cannot_save", "locked.yaml"},
		"broken": {http.StatusUnprocessableEntity, "file_has_mistake", `"Fix broken.yaml first; nothing was saved."`},
		"stale":  {http.StatusConflict, "changed_since_load", "stale's tool settings changed outside this page"},
		"offline": {
			http.StatusConflict,
			"not_connected",
			"offline isn't connected, so mini can't check its tools and nothing was saved",
		},
	}
	for server, tc := range cases {
		t.Run(server, func(t *testing.T) {
			p := newPage(t)
			token := p.redeem(p.open(server))

			status, body := p.do(request{
				method: http.MethodPost,
				path:   "/api/apply",
				body:   `{"tools":{"a":"disabled"},"loaded":{"new_tools":"enabled","tools":{}}}`,
				edit:   bearer(token),
			})

			if status != tc.status || !strings.Contains(string(body), `"`+tc.code+`"`) ||
				!strings.Contains(string(body), tc.message) {
				t.Errorf("POST /api/apply = %d %s, want %d %s saying %q", status, body, tc.status, tc.code, tc.message)
			}
		})
	}
}

func TestApply_refusesABodyItCantBeSureOf(t *testing.T) {
	for _, body := range []string{
		`{"tools":{"drop":"disabled"}}`,
		`{"tools":{"drop":"disabled"},"loaded":{"new_tools":"enabled"}}`,
		`{"new_tools":"off","loaded":{"new_tools":"enabled","tools":{}}}`,
		`{"tools":{"drop":"approval"},"loaded":{"new_tools":"enabled","tools":{}}}`,
	} {
		p := newPage(t)
		token := p.redeem(p.open("svc"))

		status, _ := p.do(
			request{method: http.MethodPost, path: "/api/apply", body: body, edit: bearer(token)},
		)

		if status != http.StatusBadRequest {
			t.Errorf("POST /api/apply %s = %d, want 400", body, status)
		}
	}
}
