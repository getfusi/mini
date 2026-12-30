package transport

import (
	"errors"
	"log/slog"
	"net/url"
	"regexp"
	"strings"
)

// DisplayURL keeps only the scheme, host and path: a server URL can carry an API key in its query
// or userinfo, and nothing mini prints or logs may hold credentials.
func DisplayURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "(unparseable URL)"
	}
	return (&url.URL{Scheme: u.Scheme, Host: u.Host, Path: u.Path}).String()
}

// Stops at double quotes and brackets, since errors quote URLs with %q and pages wrap them in markup.
// A single quote is legal in a query or userinfo, so it doesn't end a URL.
var urlInText = regexp.MustCompile(`(?i)https?://[^\s"<>]+`)

// RedactURLs cuts every http(s) URL in s down to DisplayURL.
func RedactURLs(s string) string {
	return urlInText.ReplaceAllStringFunc(s, func(match string) string {
		// Punctuation that ends a sentence or clause, as in "dial http://h:8080: refused", isn't part of
		// the URL, and left on it a bare host:port wouldn't parse. Nor is the quote closing a shell word.
		trimmed := strings.TrimRight(match, ".,;:)'")
		return DisplayURL(trimmed) + match[len(trimmed):]
	})
}

// RedactedError says err with every URL in its text cut down to DisplayURL, and unwraps to err,
// so errors.Is and errors.As still see the original.
func RedactedError(err error) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	shown := RedactURLs(msg)
	if shown == msg {
		return err
	}
	return &redactedError{msg: shown, err: err}
}

type redactedError struct {
	msg string
	err error
}

func (e *redactedError) Error() string { return e.msg }
func (e *redactedError) Unwrap() error { return e.err }

// ScrubURLError cuts the URL of the *url.Error in err's chain down to DisplayURL in place, so the
// error carries no query or userinfo even for a caller that unwraps it. net/http builds a new
// *url.Error for every request, so nothing else shares it.
func ScrubURLError(err error) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		urlErr.URL = DisplayURL(urlErr.URL)
	}
	return err
}

// RedactLogAttr is a slog ReplaceAttr that redacts URLs in every string, error and *url.URL a log
// line carries, so a log call that forgets RedactedError still writes no credentials. Other kinds,
// the record's own time among them, keep their usual formatting.
func RedactLogAttr(_ []string, a slog.Attr) slog.Attr {
	switch v := a.Value.Any().(type) {
	case string:
		return slog.String(a.Key, RedactURLs(v))
	case error:
		return slog.Any(a.Key, RedactedError(v))
	case *url.URL:
		if v != nil {
			return slog.String(a.Key, DisplayURL(v.String()))
		}
	}
	return a
}
