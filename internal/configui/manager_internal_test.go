//go:build test

package configui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/testutil"
	"github.com/getfusi/mini/internal/webtheme"
)

type fakeBackend map[string]ServerView

func (b fakeBackend) Servers(names []string) []ServerSummary {
	var out []ServerSummary
	for _, name := range names {
		if view, ok := b[name]; ok {
			out = append(out, ServerSummary{Name: name, State: view.State})
		}
	}
	return out
}

func (b fakeBackend) Server(name string) (ServerView, error) {
	view, ok := b[name]
	if !ok {
		return ServerView{}, ErrUnknownServer
	}
	return view, nil
}

// ApplyVisibility refuses a server named "locked", as a file mini can't rewrite would.
func (b fakeBackend) ApplyVisibility(name string, p Permissions) (ServerView, error) {
	view, ok := b[name]
	switch {
	case !ok:
		return ServerView{}, ErrUnknownServer
	case name == "locked":
		return ServerView{}, fmt.Errorf("%w locked.yaml: it uses a YAML anchor", ErrCannotSave)
	}
	view.Permissions = p
	b[name] = view
	return view, nil
}

func (b fakeBackend) Call(_ context.Context, req CallRequest) (CallResult, error) {
	switch {
	case req.Tool == "fails":
		return CallResult{}, errors.New("upstream refused")
	case req.Tool != "getData":
		return CallResult{}, ErrUnknownTool
	case !bytes.HasPrefix(req.Arguments, []byte("{")):
		return CallResult{}, ErrBadArguments
	}
	return CallResult{Raw: req.Arguments, Agent: req.Arguments}, nil
}

type page struct {
	t     *testing.T
	m     *Manager
	clock *clock.Fake
	base  string
}

func newPage(t *testing.T) *page {
	t.Helper()
	backend := fakeBackend{
		"svc":    {Name: "svc", State: StateReady, Tools: []Tool{{Name: "getData"}, {Name: "drop", Hidden: true}}},
		"other":  {Name: "other", State: StateReady},
		"locked": {Name: "locked", State: StateReady},
	}
	c := clock.NewFake()
	m := NewManager(backend, c)
	t.Cleanup(m.Close)
	return &page{t: t, m: m, clock: c}
}

// open returns a fresh link's entry token and points the page at the link's host.
func (p *page) open(servers ...string) string {
	p.t.Helper()
	link, err := url.Parse(p.m.Open(servers))
	if err != nil || link.Host == "" {
		p.t.Fatalf("Open = %q (%v), want a link", link, err)
	}
	p.base = "http://" + link.Host
	fragment, err := url.ParseQuery(link.Fragment)
	if err != nil {
		p.t.Fatalf("Open = %q: fragment: %v", link, err)
	}
	return fragment.Get("t")
}

func (p *page) redeem(entry string) string {
	p.t.Helper()
	status, body := p.do(
		request{method: http.MethodPost, path: "/api/session", body: `{"entry":"` + entry + `"}`, edit: nil},
	)
	var session struct{ Bearer string }
	if err := json.Unmarshal(body, &session); status != http.StatusOK || err != nil {
		p.t.Fatalf("redeem = %d %s, want a session", status, body)
	}
	return session.Bearer
}

type request struct {
	method, path, body string
	edit               func(*http.Request)
}

func (p *page) do(r request) (int, []byte) {
	p.t.Helper()
	req, err := http.NewRequest(r.method, p.base+r.path, strings.NewReader(r.body))
	if err != nil {
		p.t.Fatal(err)
	}
	req.Header.Set("Origin", p.base) // as a browser does on a same-origin fetch
	if r.body != "" {
		req.Header.Set("Content-Type", "application/json; charset=utf-8")
	}
	if r.edit != nil {
		r.edit(req)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		p.t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		p.t.Fatal(err)
	}
	return resp.StatusCode, data
}

func bearer(token string) func(*http.Request) {
	return func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+token) }
}

// advance waits for the janitor's ticker first, so the move can't land before the ticker exists.
func (p *page) advance(d time.Duration) {
	p.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := p.clock.BlockUntilContext(ctx, 1); err != nil {
		p.t.Fatal("the janitor's ticker never started")
	}
	p.clock.Advance(d)
}

func TestPage_linkOpensASessionThatShowsItsServer(t *testing.T) {
	p := newPage(t)
	token := p.redeem(p.open("svc"))

	listStatus, list := p.do(request{method: http.MethodGet, path: "/api/servers", body: "", edit: bearer(token)})
	viewStatus, view := p.do(
		request{method: http.MethodGet, path: "/api/server?server=svc", body: "", edit: bearer(token)},
	)

	if listStatus != http.StatusOK || string(list) != `[{"name":"svc","state":"ready"}]`+"\n" {
		t.Errorf("GET /api/servers = %d %s, want only svc", listStatus, list)
	}
	want := `{"name":"svc","state":"ready","new_tools":"visible","listed":[],"tools":[{"name":"getData","hidden":false},{"name":"drop","hidden":true}]}` + "\n"
	if viewStatus != http.StatusOK || string(view) != want {
		t.Errorf("GET /api/server = %d %s, want %s", viewStatus, view, want)
	}
}

func TestPage_linkNamesItsServerBesideTheEntry(t *testing.T) {
	p := newPage(t)
	link, err := url.Parse(p.m.Open([]string{"svc"}))
	if err != nil {
		t.Fatal(err)
	}
	fragment, err := url.ParseQuery(link.Fragment)
	if err != nil || fragment.Get("s") != "svc" || fragment.Get("t") == "" {
		t.Errorf("link fragment = %q (%v), want t=<entry> and s=svc", link.Fragment, err)
	}
}

func TestPage_aLinkAfterASignInSaysASignInOpenedIt(t *testing.T) {
	p := newPage(t)
	link, err := url.Parse(p.m.OpenAfterLogin("svc"))
	if err != nil {
		t.Fatal(err)
	}
	fragment, err := url.ParseQuery(link.Fragment)
	if err != nil || fragment.Get("login") != "1" || fragment.Get("s") != "svc" {
		t.Errorf("OpenAfterLogin(svc) fragment = %q (%v), want s=svc and login=1", link.Fragment, err)
	}
	plain, _ := url.Parse(p.m.Open([]string{"svc"}))
	if strings.Contains(plain.Fragment, "login=") {
		t.Errorf("Open fragment = %q, want no login flag on a page the user opened", plain.Fragment)
	}
}

func TestPage_serverWithNoToolsYetShowsAnEmptyList(t *testing.T) {
	p := newPage(t)
	token := p.redeem(p.open("other"))

	status, view := p.do(request{method: http.MethodGet, path: "/api/server?server=other", edit: bearer(token)})

	if want := `{"name":"other","state":"ready","new_tools":"visible","listed":[],"tools":[]}` + "\n"; status != http.StatusOK ||
		string(view) != want {
		t.Errorf("GET /api/server = %d %s, want %s", status, view, want)
	}
}

func TestPage_serverRemovedFromMiniIsNoLongerListed(t *testing.T) {
	p := newPage(t)
	token := p.redeem(p.open("gone"))

	listStatus, list := p.do(request{method: http.MethodGet, path: "/api/servers", edit: bearer(token)})
	viewStatus, view := p.do(request{method: http.MethodGet, path: "/api/server?server=gone", edit: bearer(token)})

	if listStatus != http.StatusOK || string(list) != "[]\n" || viewStatus != http.StatusNotFound {
		t.Errorf("servers = %d %s, server = %d; want an empty list and 404", listStatus, list, viewStatus)
	}
	var reply struct{ Message, Command string }
	if err := json.Unmarshal(view, &reply); err != nil || reply.Command != "mini ls" ||
		strings.Contains(reply.Message, "`") {
		t.Errorf("GET /api/server for a removed server = %s, want mini ls as its command and no backticks", view)
	}
}

func TestPage_rejectsRequestsWithoutTheRightHostOriginTypeOrSession(t *testing.T) {
	p := newPage(t)
	token := p.redeem(p.open("svc"))
	for name, tc := range map[string]struct {
		request
		want int
	}{
		"host other than 127.0.0.1:<port>": {method: http.MethodPost, path: "/api/touch", body: "{}", edit: func(r *http.Request) {
			bearer(token)(r)
			r.Host = strings.Replace(r.URL.Host, "127.0.0.1", "localhost", 1)
		}, want: http.StatusForbidden},
		"foreign origin": {method: http.MethodPost, path: "/api/touch", body: "{}", edit: func(r *http.Request) {
			bearer(token)(r)
			r.Header.Set("Origin", "https://attacker.example")
		}, want: http.StatusForbidden},
		"form post": {method: http.MethodPost, path: "/api/touch", body: "a=b", edit: func(r *http.Request) {
			bearer(token)(r)
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}, want: http.StatusUnsupportedMediaType},
		"no bearer":          {method: http.MethodPost, path: "/api/touch", body: "{}", want: http.StatusUnauthorized},
		"server not granted": {method: http.MethodGet, path: "/api/server?server=other", edit: bearer(token), want: http.StatusNotFound},
		"unknown bearer":     {method: http.MethodPost, path: "/api/touch", body: "{}", edit: bearer("not-a-session"), want: http.StatusUnauthorized},
	} {
		t.Run(name, func(t *testing.T) {
			if status, body := p.do(tc.request); status != tc.want {
				t.Errorf("%s %s = %d %s, want %d", tc.method, tc.path, status, body, tc.want)
			}
		})
	}
}

func TestPage_refusesASpentOrStaleLink(t *testing.T) {
	for name, spoil := range map[string]func(p *page, entry string){
		"already used": func(p *page, entry string) { p.redeem(entry) },
		"a minute old": func(p *page, _ string) {
			p.advance(entryTTL / 2)
			p.open("svc") // keeps the port open past the first link's expiry
			p.advance(entryTTL / 2)
		},
	} {
		t.Run(name, func(t *testing.T) {
			p := newPage(t)
			entry := p.open("svc")
			spoil(p, entry)

			status, _ := p.do(
				request{method: http.MethodPost, path: "/api/session", body: `{"entry":"` + entry + `"}`, edit: nil},
			)

			if status != http.StatusUnauthorized {
				t.Errorf("redeem = %d, want %d", status, http.StatusUnauthorized)
			}
		})
	}
}

func TestSession_endsAfterAnHourWithoutATouch(t *testing.T) {
	for name, tc := range map[string]struct {
		touched bool
		alive   bool
	}{
		"polled with GETs": {touched: false, alive: false},
		"touched":          {touched: true, alive: true},
	} {
		t.Run(name, func(t *testing.T) {
			p := newPage(t)
			token := p.redeem(p.open("svc"))
			p.advance(idleTimeout - 10*time.Minute)
			if tc.touched {
				p.do(request{method: http.MethodPost, path: "/api/touch", body: "{}", edit: bearer(token)})
			} else {
				p.do(request{method: http.MethodGet, path: "/api/servers", edit: bearer(token)})
			}

			p.advance(20 * time.Minute)

			if _, alive := p.m.liveSession(token, false); alive != tc.alive {
				t.Errorf("session alive 1h10m in = %v, want %v", alive, tc.alive)
			}
		})
	}
}

func TestSession_endsAfterEightHoursEvenWhenTouched(t *testing.T) {
	p := newPage(t)
	token := p.redeem(p.open("svc"))
	for range 10 {
		p.advance(50 * time.Minute)
		p.m.liveSession(token, true)
	}

	if _, alive := p.m.liveSession(token, false); alive {
		t.Error("session alive after 8h20m of touches, want it ended at 8h")
	}
}

func TestManager_closesThePortOnceNothingIsLive(t *testing.T) {
	for name, live := range map[string]func(p *page){
		"unused link":     func(p *page) { p.open("svc") },
		"expired session": func(p *page) { p.redeem(p.open("svc")) },
	} {
		t.Run(name, func(t *testing.T) {
			p := newPage(t)
			live(p)
			closed := p.m.listener.closed

			p.advance(idleTimeout)

			testutil.WaitForReceive(t, closed, "the page's port to close")
			if link := p.m.Open([]string{"svc"}); link == "" {
				t.Error("Open after the port closed = \"\", want a link on a new port")
			}
		})
	}
}

func TestManager_opensNoLinkOnceClosed(t *testing.T) {
	p := newPage(t)
	p.m.Close()

	if link := p.m.Open([]string{"svc"}); link != "" || p.m.listener != nil {
		t.Errorf("Open after Close = %q with listener %v, want no link and no port", link, p.m.listener)
	}
}

func TestPage_anEndedSessionRepliesSessionExpired(t *testing.T) {
	p := newPage(t)
	p.open("svc")

	status, body := p.do(request{method: http.MethodGet, path: "/api/servers", edit: bearer("ended")})

	var reply struct{ Error string }
	if err := json.Unmarshal(body, &reply); err != nil || status != http.StatusUnauthorized ||
		reply.Error != "session_expired" {
		t.Errorf("GET /api/servers with an ended session = %d %s, want 401 session_expired", status, body)
	}
}

func TestPage_callRunsASessionServersToolWithItsArguments(t *testing.T) {
	p := newPage(t)
	token := p.redeem(p.open("svc"))
	call := func(body string) (int, string) {
		status, data := p.do(request{method: http.MethodPost, path: "/api/call", body: body, edit: bearer(token)})
		return status, string(data)
	}

	status, body := call(`{"server":"svc","tool":"getData","arguments":{"id":"a-1"}}`)
	if want := `{"raw":{"id":"a-1"},"agent":{"id":"a-1"},"raw_tokens":0,"agent_tokens":0}` + "\n"; status != http.StatusOK ||
		body != want {
		t.Errorf("call getData = %d %s, want %s", status, body, want)
	}
	for req, want := range map[string]int{
		`{"server":"svc","tool":"nope","arguments":{}}`:      http.StatusNotFound,
		`{"server":"other","tool":"getData","arguments":{}}`: http.StatusNotFound,
		`{"server":"svc","tool":"getData","arguments":[1]}`:  http.StatusBadRequest,
		`{"server":"svc","tool":"fails","arguments":{}}`:     http.StatusBadGateway,
		`{"server":"svc"`: http.StatusBadRequest,
	} {
		if status, body := call(req); status != want {
			t.Errorf("call %s = %d %s, want %d", req, status, body, want)
		}
	}
}

func TestPage_embedsTheHeaderMarkSoTheBandPaintsWithIt(t *testing.T) {
	p := newPage(t)
	p.open("svc")
	resp, err := http.Get(p.base + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	page, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(string(page), `src="`+webtheme.MarkDataURI()+`"`) ||
		strings.Contains(string(page), "theme/mini-mark.webp") ||
		resp.Header.Get("Content-Type") != "text/html; charset=utf-8" {
		t.Errorf("GET / = %s %q, want an HTML page with the mark as a data URI", resp.Header.Get("Content-Type"), page)
	}
}

func TestPage_linksTheTabIconAsADataURI(t *testing.T) {
	page := string(indexHTML())

	if !strings.Contains(page, `<link rel="icon" type="image/png" href="`+webtheme.IconDataURI()+`">`) {
		t.Errorf("the config page has no tab icon link with mini's icon as a data URI, so the browser asks for "+
			"/favicon.ico; page starts %.600q", page)
	}
}

func TestPage_headerIsTheSmallMarkWithoutTheSiteBand(t *testing.T) {
	page := string(indexHTML())

	if !strings.Contains(page, `<header class="masthead">`) || strings.Contains(page, `class="band"`) {
		t.Errorf("the config page's header is not the small masthead; page starts %.600q", page)
	}
}
