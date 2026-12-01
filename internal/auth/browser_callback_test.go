//go:build test

package auth

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"golang.org/x/oauth2"
)

type flushRecorder struct {
	*httptest.ResponseRecorder
	results           chan loginCallbackResult
	flushedBeforeSend bool
}

func (r *flushRecorder) Flush() {
	r.flushedBeforeSend = len(r.results) == 0
	r.ResponseRecorder.Flush()
}

func TestLoginCallback_theBrowserHasItsResponseBeforeTheWaiterGetsTheToken(t *testing.T) {
	for name, next := range map[string]string{"redirect": "http://127.0.0.1:1/#t=entry", "success page": ""} {
		t.Run(name, func(t *testing.T) {
			results := make(chan loginCallbackResult, 1)
			callback := &loginCallback{
				want:       callbackExpectation{state: "s"},
				exchange:   func(string) (*oauth2.Token, error) { return &oauth2.Token{AccessToken: "tok"}, nil },
				results:    results,
				afterLogin: func() string { return next },
			}
			rec := &flushRecorder{ResponseRecorder: httptest.NewRecorder(), results: results}

			callback.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/callback?state=s&code=c", nil))

			if len(results) != 1 || !rec.flushedBeforeSend {
				t.Errorf("result sent = %v, flushed before it = %v; want the response out before the token, "+
					"since the waiter closes the server", len(results) == 1, rec.flushedBeforeSend)
			}
		})
	}
}

func TestLoginCallback_aFailedLoginShowsItsErrorPageInsteadOfRedirecting(t *testing.T) {
	callback := &loginCallback{
		want:       callbackExpectation{state: "s"},
		exchange:   func(string) (*oauth2.Token, error) { return nil, errors.New("invalid_grant") },
		results:    make(chan loginCallbackResult, 1),
		afterLogin: func() string { return "http://127.0.0.1:1/#t=entry" },
	}
	rec := httptest.NewRecorder()

	callback.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/callback?state=s&code=c", nil))

	if rec.Code == http.StatusSeeOther || rec.Header().Get("Location") != "" {
		t.Errorf("failed login answered %d to %q; want the error page, which is the browser's only explanation",
			rec.Code, rec.Header().Get("Location"))
	}
}
