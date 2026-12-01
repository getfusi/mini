//go:build test

package auth

import (
	"crypto/sha256"
	"encoding/base64"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLoginPage_headerIsTheSmallMarkWithoutTheSiteBand(t *testing.T) {
	rec := httptest.NewRecorder()

	writeLoginPage(
		rec,
		200,
		loginResultPage(newLoginTarget("linear", "https://mcp.linear.app/mcp"), clientRegistered, nil),
	)

	body := rec.Body.String()
	if !strings.Contains(body, `<header class="masthead">`) || strings.Contains(body, `class="band"`) {
		t.Errorf("the sign-in page's header is not the small masthead; page starts %.1500q", body)
	}
}

func TestLoginPage_thePolicyAllowsTheNameFittingScriptByItsHash(t *testing.T) {
	rec := httptest.NewRecorder()

	writeLoginPage(rec, 200, loginResultPage(newLoginTarget("sequentialthinking", ""), clientRegistered, nil))

	body := rec.Body.String()
	start, end := strings.Index(body, "<script>"), strings.Index(body, "</script>")
	if start < 0 || end < start {
		t.Fatalf("no inline script in the page; page ends %.300q", body[max(0, len(body)-300):])
	}
	sum := sha256.Sum256([]byte(body[start+len("<script>") : end]))
	want := "script-src 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, want) {
		t.Errorf("Content-Security-Policy = %q, want it to allow the page's script with %s", csp, want)
	}
}
