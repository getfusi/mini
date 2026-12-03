package auth

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"unicode"
	"unicode/utf8"

	"golang.org/x/oauth2"
)

type loginCallbackResult struct {
	token *oauth2.Token
	err   error
}

type authorizationResponse struct {
	state string
	code  string
	// iss is nil when the response carries none, which the spec treats differently from an empty one.
	iss         *string
	providerErr *providerError
}

type providerError struct {
	code        string
	description string
}

func (e *providerError) Error() string {
	summary := "oauth authorization failed: " + printableLoginText(e.code, loginFieldBytes)
	if e.code == "access_denied" {
		summary = "access was denied"
	}
	description := printableLoginText(e.description, loginFieldBytes)
	if description == "" {
		return summary
	}
	return summary + ": " + description
}

func parseAuthorizationResponse(q url.Values) authorizationResponse {
	resp := authorizationResponse{state: q.Get("state"), code: q.Get("code")}
	if q.Has("iss") {
		iss := q.Get("iss")
		resp.iss = &iss
	}
	if q.Has("error") {
		resp.providerErr = &providerError{code: q.Get("error"), description: q.Get("error_description")}
	}
	return resp
}

// ExpectedIssuer is the authorization server a login was sent to, from its validated metadata.
type ExpectedIssuer struct {
	Issuer string
	// AlwaysSent is the server's promise to put iss on every response, so a missing one is forged.
	AlwaysSent bool
}

// check guards against a mix-up attack: a response from another authorization server must not
// have its code exchanged at this server's token endpoint.
// https://github.com/modelcontextprotocol/modelcontextprotocol/blob/8e12bf3c/docs/specification/2026-07-28/basic/authorization/index.mdx?plain=1#L192-L211
func (e ExpectedIssuer) check(resp authorizationResponse) error {
	if resp.iss == nil {
		if e.AlwaysSent {
			return errors.New("oauth authorization response is missing iss, which its server always sends")
		}
		return nil
	}
	if e.Issuer != "" && *resp.iss != e.Issuer {
		return fmt.Errorf(
			"oauth authorization response came from issuer %q, not %q",
			printableLoginText(*resp.iss, loginFieldBytes),
			e.Issuer,
		)
	}
	return nil
}

type callbackExpectation struct {
	state  string
	issuer ExpectedIssuer
}

type loginCallback struct {
	want       callbackExpectation
	target     loginTarget
	client     clientSource
	exchange   func(code string) (*oauth2.Token, error)
	claimed    atomic.Bool
	results    chan<- loginCallbackResult
	afterLogin func() string
}

func (c *loginCallback) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	resp := parseAuthorizationResponse(r.URL.Query())
	if resp.state != c.want.state {
		writeLoginPage(w, http.StatusBadRequest, staleSignInPage())
		return
	}
	outcome, complete := callbackOutcomeOf(resp, c.want.issuer)
	if !complete {
		writeLoginPage(w, http.StatusBadRequest, missingCodePage(c.target))
		return
	}
	if !c.claimed.CompareAndSwap(false, true) {
		writeLoginPage(w, http.StatusConflict, alreadyReceivedPage(c.target))
		return
	}
	result := c.finish(outcome)
	page := c.explain(&result)
	if next := c.nextPage(result); next != "" {
		writeLoginRedirect(w, r, next)
	} else {
		writeLoginPage(w, http.StatusOK, page)
	}
	select {
	case c.results <- result:
	default:
	}
}

func (c *loginCallback) nextPage(result loginCallbackResult) string {
	if result.err != nil || c.afterLogin == nil {
		return ""
	}
	return c.afterLogin()
}

func (c *loginCallback) explain(result *loginCallbackResult) loginPage {
	page := loginResultPage(c.target, c.client, result.err)
	if result.err != nil {
		result.err = &failedLogin{page: page, err: result.err}
	}
	return page
}

func (c *loginCallback) finish(outcome callbackOutcome) loginCallbackResult {
	if outcome.err != nil {
		return loginCallbackResult{err: outcome.err}
	}
	token, err := c.exchange(outcome.code)
	return loginCallbackResult{token: token, err: err}
}

type callbackOutcome struct {
	code string
	err  error
}

func callbackOutcomeOf(resp authorizationResponse, issuer ExpectedIssuer) (outcome callbackOutcome, complete bool) {
	// Some providers (Linear) send errors without iss even when they advertise it. An error has
	// no code to exchange, so accepting it can't help a mix-up attack.
	if resp.providerErr != nil && resp.iss == nil {
		return callbackOutcome{err: resp.providerErr}, true
	}
	if err := issuer.check(resp); err != nil {
		return callbackOutcome{err: err}, true
	}
	if resp.providerErr != nil {
		return callbackOutcome{err: resp.providerErr}, true
	}
	return callbackOutcome{code: resp.code}, resp.code != ""
}

const (
	loginFieldBytes = 256
	// Holds an issuer or provider error in full: two loginFieldBytes fields plus their prefix.
	loginPageDetailBytes = 1024
)

func printableLoginText(value string, maxBytes int) string {
	var out strings.Builder
	for _, r := range value {
		if !unicode.IsPrint(r) {
			continue
		}
		if out.Len()+utf8.RuneLen(r) > maxBytes {
			break
		}
		out.WriteRune(r)
	}
	return out.String()
}
