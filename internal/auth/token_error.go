package auth

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/oauth2"

	"github.com/getfusi/mini/internal/termtext"
	"github.com/getfusi/mini/internal/transport"
)

// TokenRefusal replaces oauth2's message, which prints the whole response body when a refusal has no error code.
type TokenRefusal struct {
	Refusal *oauth2.RetrieveError
	Detail  string
}

func (e *TokenRefusal) Error() string {
	return "oauth2: cannot fetch token: " + e.Reason()
}

// Reason is the provider's HTTP status and what it said, with the secrets mini sent hidden.
func (e *TokenRefusal) Reason() string {
	reason := e.Refusal.Response.Status
	if e.Refusal.ErrorCode != "" {
		reason += ": " + strings.TrimPrefix(e.Refusal.Error(), "oauth2: ")
	}
	if e.Detail != "" {
		reason += `. The provider said: "` + e.Detail + `"`
	}
	return reason
}

func (e *TokenRefusal) Unwrap() error { return e.Refusal }

// safeTokenError keeps what a refusal says without the values mini sent, which some providers repeat in it.
func safeTokenError(err error, sent ...tokenSecret) error {
	if err == nil {
		return nil
	}
	var refusal *oauth2.RetrieveError
	if !errors.As(err, &refusal) {
		return safeTokenResponseFailure(err)
	}
	status := tokenResponseStatus(refusal.Response) //nolint:bodyclose // it holds only the status, with no body
	safe := &oauth2.RetrieveError{ErrorCode: refusal.ErrorCode, Response: status}
	redact := redactorOf(sent, refusal.Response)
	result := &TokenRefusal{Refusal: safe}
	if refusal.ErrorCode != "" {
		safe.ErrorDescription = cleanTokenMessage(refusal.ErrorDescription, redact)
		safe.ErrorURI = redact.labels.Replace(redact.secrets.Replace(refusal.ErrorURI))
	} else if !isHTML(refusal.Response) {
		result.Detail = cleanTokenMessage(string(refusal.Body), redact)
	}
	return result
}

func tokenResponseStatus(response *http.Response) *http.Response {
	code := response.StatusCode
	status := strings.TrimSpace(fmt.Sprintf("%d %s", code, http.StatusText(code)))
	return &http.Response{StatusCode: code, Status: status}
}

func isHTML(response *http.Response) bool {
	contentType, _, _ := strings.Cut(response.Header.Get("Content-Type"), ";")
	return strings.EqualFold(strings.TrimSpace(contentType), "text/html")
}

func cleanTokenMessage(message string, redact tokenRedactor) string {
	message = redact.labels.Replace(transport.RedactURLs(redact.secrets.Replace(message)))
	message = termtext.Line(strings.Join(strings.Fields(message), " "))
	const limit = 300
	runes := []rune(message)
	if len(runes) > limit {
		return string(runes[:limit]) + "…"
	}
	return message
}

func safeTokenResponseFailure(err error) error {
	// oauth2 flattens decoding errors into strings, which can quote a value from the response.
	switch msg := err.Error(); {
	case strings.HasPrefix(msg, "oauth2: cannot parse json:"),
		strings.HasPrefix(msg, "oauth2: cannot parse response:"):
		return errors.New("oauth2: cannot parse token response")
	case strings.HasPrefix(msg, "oauth2: cannot fetch token:"):
		return errors.New("oauth2: cannot read token response")
	}
	return transport.ScrubURLError(err)
}

type tokenSecretKind string

const (
	refreshTokenSecret  tokenSecretKind = "refresh token"
	loginCodeSecret     tokenSecretKind = "login code"
	loginVerifierSecret tokenSecretKind = "login verifier"
	clientSecret        tokenSecretKind = "client secret"
)

type tokenSecret struct {
	kind  tokenSecretKind
	value string
}

func (s tokenSecret) label() string {
	if s.kind == clientSecret {
		runes := []rune(s.value)
		if len(runes) >= 20 {
			return "[client secret hidden, ends in " + string(runes[len(runes)-4:]) + "]"
		}
	}
	return "[" + string(s.kind) + " hidden]"
}

type secretReplacement struct {
	form, marker string
}

type tokenRedactor struct {
	secrets, labels *strings.Replacer
}

func redactorOf(secrets []tokenSecret, response *http.Response) tokenRedactor {
	var replacements []secretReplacement
	var labels []string
	for i, secret := range secrets {
		if secret.value == "" {
			continue
		}
		// Spaces in labels would end URL matches before the rest of a query is removed.
		marker := "MINI-SECRET-HIDDEN-" + strconv.Itoa(i) + "-END"
		labels = append(labels, marker, secret.label())
		for _, form := range secretForms(secret.value) {
			replacements = append(replacements, secretReplacement{form, marker})
		}
		if secret.kind == clientSecret {
			if basic := basicCredentials(response); basic != "" {
				replacements = append(replacements, secretReplacement{basic, marker})
			}
		}
	}
	return tokenRedactor{secrets: secretReplacer(replacements), labels: strings.NewReplacer(labels...)}
}

func secretReplacer(replacements []secretReplacement) *strings.Replacer {
	slices.SortStableFunc(replacements, func(a, b secretReplacement) int { return len(b.form) - len(a.form) })
	pairs := make([]string, 0, 2*len(replacements))
	for _, replacement := range replacements {
		pairs = append(pairs, replacement.form, replacement.marker)
	}
	return strings.NewReplacer(pairs...)
}

func secretForms(secret string) []string {
	query := url.QueryEscape(secret)
	path := url.PathEscape(secret)
	percentSpace := strings.ReplaceAll(query, "+", "%20")
	encoded, _ := json.Marshal(secret) //nolint:errcheck // a string always marshals
	escaped := string(encoded[1 : len(encoded)-1])
	return []string{
		secret, query, path, percentSpace,
		lowerPercentHex(query), lowerPercentHex(path), lowerPercentHex(percentSpace),
		escaped, strings.ReplaceAll(escaped, "/", `\/`),
	}
}

func lowerPercentHex(encoded string) string {
	lower := []byte(encoded)
	for i := 0; i+2 < len(lower); i++ {
		if lower[i] == '%' {
			copy(lower[i+1:i+3], strings.ToLower(encoded[i+1:i+3]))
			i += 2
		}
	}
	return string(lower)
}

func basicCredentials(response *http.Response) string {
	if response.Request == nil {
		return ""
	}
	// Use the request for this refusal because oauth2 can retry with a different auth style.
	basic, _ := strings.CutPrefix(response.Request.Header.Get("Authorization"), "Basic ")
	return basic
}
