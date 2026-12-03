package auth

import (
	"cmp"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"errors"
	"html/template"
	"net/http"
	"net/url"

	"github.com/getfusi/mini/internal/webtheme"
)

//go:embed login_page.html
var loginPageHTML string

var miniIconURL = template.URL(webtheme.IconDataURI())

var miniMarkURL = template.URL(webtheme.MarkDataURI())

// fitNameScript steps the name down until it fits on one line, as the config page does; only a word too long
// even at the smallest size wraps. The policy allows it by hash, so no other script can run.
const fitNameScript = `(function () {
  var h = document.querySelector("h1");
  if (!h) return;
  function fit() {
    h.classList.remove("is-wrapped");
    for (var s of [72, 56, 44]) {
      h.style.fontSize = s + "px";
      if (h.scrollWidth <= h.clientWidth) return;
    }
    h.classList.add("is-wrapped");
  }
  fit();
  if (document.fonts) document.fonts.ready.then(fit);
})();`

var fitNameScriptHash = func() string {
	sum := sha256.Sum256([]byte(fitNameScript))
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}()

var loginPageTemplate = template.Must(template.New("login").
	Funcs(template.FuncMap{
		"fitNameScript": func() template.JS { return template.JS(fitNameScript) },
		"miniIcon":      func() template.URL { return miniIconURL },
		"miniMark":      func() template.URL { return miniMarkURL },
		"themeCSS":      func() template.CSS { return template.CSS(webtheme.InlineCSS()) },
	}).
	Parse(loginPageHTML))

var offlineLoginPageCSP = "default-src 'none'; script-src " + fitNameScriptHash +
	"; style-src 'unsafe-inline'; font-src data:; img-src data:; base-uri 'none'; form-action 'none'"

type loginTarget struct {
	Name string
	Host string
	URL  string
}

func newLoginTarget(name, serverURL string) loginTarget {
	target := loginTarget{Name: name, URL: serverURL}
	if u, err := url.Parse(serverURL); err == nil {
		target.Host = u.Host
	}
	return target
}

type loginPage struct {
	Target  loginTarget
	Status  pageStatus
	Message string
	Next    nextStep
	Detail  string
}

type pageStatus int

const (
	statusFailed pageStatus = iota
	statusConnected
	statusNotConnected
	statusAlreadyReceived
	statusOldLink
)

func (s pageStatus) Label() string {
	return [...]string{"Sign-in failed", "Connected", "Not connected", "Already received", "Old sign-in link"}[s]
}

func (s pageStatus) Title() string {
	return [...]string{"sign-in failed", "connected", "not connected", "sign-in received", "old sign-in link"}[s]
}

// Only a failed sign-in is red: a repeated or stale callback says nothing about whether the sign-in worked.
func (s pageStatus) Tone() string {
	return [...]string{"danger", "success", "neutral", "neutral", "neutral"}[s]
}

func loginResultPage(target loginTarget, client clientSource, err error) loginPage {
	var providerErr *providerError
	switch {
	case err == nil:
		return loginPage{
			Target:  target,
			Status:  statusConnected,
			Message: cmp.Or(target.Name, "The server") + " is now connected to mini.",
			Next:    nextStep{Hint: "Go back to your terminal or agent. You can close this tab."},
		}
	case errors.As(err, &providerErr) && providerErr.code == "access_denied":
		return loginPage{
			Target:  target,
			Status:  statusNotConnected,
			Message: "Access was denied, so " + cmp.Or(target.Name, "the server") + " isn't connected to mini.",
			Next:    retryLogin(target),
			Detail:  printableLoginText(providerErr.description, loginFieldBytes),
		}
	default:
		return failedLoginResultPage(target, client, err)
	}
}

func writeLoginPage(w http.ResponseWriter, status int, page loginPage) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", offlineLoginPageCSP)
	w.WriteHeader(status)
	//nolint:errcheck // callback handling owns the OAuth result; this page only informs the browser.
	loginPageTemplate.Execute(w, page)
	flush(w)
}

func writeLoginRedirect(w http.ResponseWriter, r *http.Request, next string) {
	w.Header().Set("Referrer-Policy", "no-referrer")
	http.Redirect(w, r, next, http.StatusSeeOther)
	flush(w)
}

// flush sends the response before the login's result is handed over, since whoever waits on the
// result closes the callback's server and would cut off a response still in its buffer.
func flush(w http.ResponseWriter) {
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
}
