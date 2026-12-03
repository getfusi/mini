//go:build test

package transport

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestShouldStopListener_URLWithAPIKey_LogsNoCredentials(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(previous) })

	shouldStopListener(
		context.Background(),
		"https://user:PASS@mcp.example/mcp?api_key=SECRET#FRAG",
		http.StatusMethodNotAllowed,
	)

	if got := logs.String(); strings.Contains(got, "SECRET") || strings.Contains(got, "PASS") ||
		!strings.Contains(got, "https://mcp.example/mcp") {
		t.Fatalf("log = %q, want the scheme, host and path with no query, fragment or userinfo", got)
	}
}

func TestRedactedError_URLError_DropsTheQuery(t *testing.T) {
	err := &url.Error{Op: "Get", URL: "https://mcp.example/mcp?api_key=SECRET", Err: errors.New("connection reset")}

	got := RedactedError(err).Error()

	if strings.Contains(got, "SECRET") || !strings.Contains(got, "connection reset") {
		t.Fatalf("loggable error = %q, want the cause without the URL's query", got)
	}
}

func TestRedactedError_URLInPlainText_DropsItsQueryAndUserinfo(t *testing.T) {
	err := fmt.Errorf(
		"fetch metadata: status 500 from %s",
		"https://user:PASS@mcp.example/.well-known/x?api_key=SECRET",
	)

	got := RedactedError(err).Error()

	if want := "fetch metadata: status 500 from https://mcp.example/.well-known/x"; got != want {
		t.Fatalf("redacted = %q, want %q", got, want)
	}
	if !errors.Is(RedactedError(err), err) {
		t.Fatal("the redacted error doesn't unwrap to the original")
	}
}

func TestRedactURLs_quotedURLs_redactsEachAndKeepsTheQuotes(t *testing.T) {
	got := RedactURLs(`resource "https://a.example/x?k=SECRET" does not contain server "http://b.example/y?t=SECRET"`)

	if want := `resource "https://a.example/x" does not contain server "http://b.example/y"`; got != want {
		t.Fatalf("RedactURLs = %q, want %q", got, want)
	}
}

func TestScrubURLError_requestError_unwrapsToAURLErrorWithoutTheQuery(t *testing.T) {
	// Scrubbed before wrapping, as the request sites do: fmt.Errorf copies the text when it wraps.
	err := fmt.Errorf("http tools/call: %w", ScrubURLError(
		&url.Error{Op: "Post", URL: "http://u:***@127.0.0.1:1/mcp?api_key=SECRET", Err: errors.New("EOF")}))

	var urlErr *url.Error
	if !errors.As(err, &urlErr) || urlErr.URL != "http://127.0.0.1:1/mcp" || strings.Contains(err.Error(), "SECRET") {
		t.Fatalf("scrubbed error = %q, want the *url.Error kept with only scheme, host and path", err)
	}
}

func TestRedactLogAttr_stringAndErrorValues_logNoCredentials(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{ReplaceAttr: RedactLogAttr}))

	logger.Warn("failed for https://mcp.example/a?api_key=SECRET",
		"url", "https://u:PASS@mcp.example/b?api_key=SECRET",
		"err", errors.New("Post \"https://mcp.example/c?api_key=SECRET\": EOF"))

	got := logs.String()
	if strings.Contains(got, "SECRET") || strings.Contains(got, "PASS") ||
		!strings.Contains(got, "https://mcp.example/c") {
		t.Fatalf("log = %q, want every URL cut to scheme, host and path", got)
	}
}

func TestRedactURLs_quoteInQueryOrUppercaseScheme_redactsTheWholeURL(t *testing.T) {
	for _, in := range []string{"https://h.example/p?key=ab'cdSECRET", "HTTPS://h.example/p?key=SECRET"} {
		if got := RedactURLs(in); strings.Contains(got, "SECRET") {
			t.Errorf("RedactURLs(%q) = %q, want no query", in, got)
		}
	}
}

func TestRedactLogAttr_URLValue_logsItWithoutCredentials(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{ReplaceAttr: RedactLogAttr}))
	u, err := url.Parse("https://u:PASS@mcp.example/m?api_key=SECRET")
	if err != nil {
		t.Fatal(err)
	}

	logger.Info("dial", "url", u)

	if got := logs.String(); strings.Contains(got, "SECRET") || strings.Contains(got, "PASS") {
		t.Fatalf("log = %q, want the URL without query or userinfo", got)
	}
}

func TestRedactURLs_hostAndPortBeforePunctuation_keepsTheHost(t *testing.T) {
	got := RedactURLs("dial http://127.0.0.1:8080: connection refused")

	if want := "dial http://127.0.0.1:8080: connection refused"; got != want {
		t.Fatalf("RedactURLs = %q, want %q", got, want)
	}
}

func TestRedactLogAttr_timeAndNilURL_keepTheirUsualOutput(t *testing.T) {
	var plain, redacted bytes.Buffer
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	var noURL *url.URL
	slog.New(slog.NewTextHandler(&plain, nil)).Info("m", "at", at, "u", noURL)
	slog.New(slog.NewTextHandler(&redacted, &slog.HandlerOptions{ReplaceAttr: RedactLogAttr})).
		Info("m", "at", at, "u", noURL)

	if !strings.Contains(redacted.String(), "at=2026-01-02T03:04:05.000Z") ||
		!strings.Contains(redacted.String(), "u=<nil>") ||
		!strings.Contains(redacted.String(), "time=20") ||
		strings.Contains(redacted.String(), `time="`) {
		t.Fatalf("redacted log = %q, want times in RFC3339 and a nil URL as <nil>, as plain slog writes %q",
			redacted.String(), plain.String())
	}
}
