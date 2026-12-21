package configui

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
	"sync"

	"github.com/getfusi/mini/internal/response"
	"github.com/getfusi/mini/internal/webtheme"
)

//go:embed index.html
var indexPage []byte

// Built from web/ and committed so that go build needs no Node.
//
//go:embed dist
var distFiles embed.FS

const contentSecurityPolicy = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; font-src 'self'; " +
	"connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

func (m *Manager) handler(host string) http.Handler {
	assets, err := fs.Sub(distFiles, "dist")
	if err != nil {
		panic(err) // the embedded directory is fixed at build time
	}
	mux := http.NewServeMux()
	mux.Handle("GET /", fileServerWithoutListings(assets))
	mux.HandleFunc("GET /{$}", serveIndex)
	mux.Handle("GET /theme/", http.StripPrefix("/theme/", fileServerWithoutListings(webtheme.Files)))
	mux.HandleFunc("POST /api/session", m.serveSession)
	mux.HandleFunc("GET /api/server", m.withSession(m.serveServer))
	mux.HandleFunc("POST /api/apply", m.withSession(m.serveApply))
	mux.HandleFunc("POST /api/touch", m.withSession(func(w http.ResponseWriter, _ *http.Request, _ session) {
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("POST /api/call", m.withSession(m.serveCall))
	return guard(host, mux)
}

func fileServerWithoutListings(fsys fs.FS) http.Handler {
	files := http.FileServerFS(fsys)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if name == "" {
			name = "."
		}
		if info, err := fs.Stat(fsys, name); err == nil && info.IsDir() {
			http.NotFound(w, r)
			return
		}
		files.ServeHTTP(w, r)
	})
}

// guard rejects what a malicious website open in the same browser could send: a rebound DNS name
// (Host), a cross-site request (Origin) or a form post (Content-Type).
func guard(host string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", contentSecurityPolicy)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", cacheControl(r.URL.Path))
		if origin := r.Header.Get("Origin"); r.Host != host || origin != "" && origin != "http://"+host {
			writeError(w, apiError{http.StatusForbidden, "forbidden", "request from another site"})
			return
		}
		if r.Method == http.MethodPost && !isJSON(r.Header.Get("Content-Type")) {
			writeError(w, apiError{http.StatusUnsupportedMediaType, "unsupported_media_type", "send application/json"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

// The page's port is random, so a later mini, perhaps a newer version, can reuse a port whose files the
// browser cached from an earlier one.
func cacheControl(path string) string {
	if strings.HasPrefix(path, "/api/") {
		return "no-store"
	}
	return "no-cache"
}

func isJSON(contentType string) bool {
	mediaType, _, err := mime.ParseMediaType(contentType)
	return err == nil && mediaType == "application/json"
}

func (m *Manager) serveSession(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Entry string `json:"entry"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&req); err != nil {
		writeError(w, apiError{http.StatusBadRequest, "bad_request", "invalid session request"})
		return
	}
	bearer, s, ok := m.redeem(req.Entry)
	if !ok {
		writeExpired(w)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"bearer": bearer, "server": s.server})
}

type sessionHandler func(http.ResponseWriter, *http.Request, session)

// withSession admits a live bearer; only a POST counts as the user acting, so a forgotten tab that
// keeps polling still expires.
func (m *Manager) withSession(next sessionHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		bearer, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		s, ok := m.liveSession(bearer, r.Method == http.MethodPost)
		if !ok {
			writeExpired(w)
			return
		}
		next(w, r, s)
	}
}

func (m *Manager) serveServer(w http.ResponseWriter, _ *http.Request, s session) {
	view, err := m.backend.Server(s.server)
	writeServerView(w, serverReply{name: s.server, view: view, err: err})
}

func (m *Manager) serveApply(w http.ResponseWriter, r *http.Request, s session) {
	var req applyBody
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req)
	if err != nil || !req.valid() {
		writeError(w, apiError{
			http.StatusBadRequest, "bad_request",
			"send the whole permissions as {\"new_tools\": \"visible\" or \"hidden\", \"listed\": [...]}, " +
				"and the ones the page loaded as \"loaded\": {\"new_tools\": ..., \"listed\": [...]}",
		})
		return
	}
	view, err := m.backend.ApplyVisibility(s.server, ApplyRequest{
		Permissions: req.permissions(), Loaded: req.Loaded.permissions(),
	})
	writeServerView(w, serverReply{name: s.server, view: view, err: err})
}

// permissionsBody has every field required: a missing list must not read as an empty one.
type permissionsBody struct {
	NewTools string    `json:"new_tools"`
	Listed   *[]string `json:"listed"`
}

// applyBody must carry what the page loaded, or the file couldn't be checked against what the page showed.
type applyBody struct {
	permissionsBody
	Loaded *permissionsBody `json:"loaded"`
}

func (b permissionsBody) valid() bool {
	return b.Listed != nil && (b.NewTools == NewToolsVisible || b.NewTools == NewToolsHidden)
}

func (b permissionsBody) permissions() Permissions {
	return Permissions{NewTools: b.NewTools, Listed: *b.Listed}
}

func (b applyBody) valid() bool {
	return b.permissionsBody.valid() && b.Loaded != nil && b.Loaded.valid()
}

type serverReply struct {
	name string
	view ServerView
	err  error
}

func writeServerView(w http.ResponseWriter, r serverReply) {
	name, view, err := r.name, r.view, r.err
	switch {
	case errors.Is(err, ErrUnknownServer):
		writeJSON(w, http.StatusNotFound, response.BuildError(response.BuildErrorParams{
			Code:    "not_found",
			Message: name + " is no longer in mini. To see your servers, run:",
			Command: "mini ls",
		}))
	case errors.Is(err, ErrChangedSinceLoad):
		writeError(w, apiError{http.StatusConflict, "changed_since_load", "The tools for " + name +
			" changed since this page loaded. Reload to see them, then apply your change again."})
	case errors.Is(err, ErrCannotSave):
		writeError(w, apiError{http.StatusUnprocessableEntity, "cannot_save", err.Error()})
	case err != nil:
		writeError(w, apiError{http.StatusInternalServerError, "internal", err.Error()})
	default:
		if view.Tools == nil {
			view.Tools = []Tool{} // a server still connecting has none yet, and the page reads a list
		}
		if view.Listed == nil {
			view.Listed = []string{}
		}
		if view.NewTools == "" {
			view.NewTools = NewToolsVisible
		}
		writeJSON(w, http.StatusOK, view)
	}
}

func writeExpired(w http.ResponseWriter) {
	writeError(w, apiError{http.StatusUnauthorized, "session_expired", "this page's session has ended"})
}

type apiError struct {
	status        int
	code, message string
}

func writeError(w http.ResponseWriter, e apiError) {
	writeJSON(w, e.status, response.BuildError(response.BuildErrorParams{Code: e.code, Message: e.message}))
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v) //nolint:errcheck // a failed write means the page went away
}

var indexHTML = sync.OnceValue(func() []byte {
	page := bytes.Replace(
		indexPage,
		[]byte(`src="theme/mini-mark.webp"`),
		[]byte(`src="`+webtheme.MarkDataURI()+`"`),
		1,
	)
	return bytes.Replace(page, []byte(`href="theme/mini-icon.png"`), []byte(`href="`+webtheme.IconDataURI()+`"`), 1)
})

// The page embeds the header mark, so the header paints with its mark instead of an empty tile.
func serveIndex(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(indexHTML()) //nolint:errcheck // A failed write means the browser went away.
}
