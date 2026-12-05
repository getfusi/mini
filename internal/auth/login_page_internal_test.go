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
	const open = `<script type="module">`
	start, end := strings.Index(body, open), strings.Index(body, "</script>")
	if start < 0 || end < start {
		t.Fatalf("no inline script in the page; page ends %.300q", body[max(0, len(body)-300):])
	}
	sum := sha256.Sum256([]byte(body[start+len(open) : end]))
	want := "script-src 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, want) {
		t.Errorf("Content-Security-Policy = %q, want it to allow the page's script with %s", csp, want)
	}
}

func TestLoginPage_aPageNamingNoServerStillHasAHeading(t *testing.T) {
	rec := httptest.NewRecorder()

	writeLoginPage(rec, 200, staleSignInPage())

	if body := rec.Body.String(); !strings.Contains(body, `<h1 class="sign-in-status sign-in-neutral">`) {
		t.Errorf("a page naming no server has no h1; want its status as the heading; body %.2000q", body)
	}
}

func TestLoginPage_cannotBeFramed(t *testing.T) {
	rec := httptest.NewRecorder()

	writeLoginPage(rec, 200, staleSignInPage())

	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "frame-ancestors 'none'") {
		t.Errorf("Content-Security-Policy = %q, want frame-ancestors 'none' so no site can frame the page", csp)
	}
}

func TestLoginPage_footerCreditsFusiAfterTheGitHubLinkWithAnInlinedLogo(t *testing.T) {
	rec := httptest.NewRecorder()

	writeLoginPage(
		rec,
		200,
		loginResultPage(newLoginTarget("atlassian", "https://mcp.atlassian.com/v1/mcp"), clientRegistered, nil),
	)

	body := rec.Body.String()
	github := strings.Index(body, `<a href="https://github.com/getfusi/mini">mini on GitHub</a>`)
	credit := strings.Index(
		body,
		`<a class="by-fusi" href="https://getfusi.com">mini is by <img src="data:image/webp;base64,`,
	)
	footerEnd := strings.Index(body, "</footer>")
	if github < 0 || credit < github || footerEnd < credit {
		t.Errorf(
			"want the footer to end with a getfusi.com credit holding the fusi logo inline, after the GitHub link; "+
				"page ends %.3000q",
			body[max(0, len(body)-3000):],
		)
	}
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "img-src data:") {
		t.Errorf("Content-Security-Policy = %q, want img-src data: so the inlined logo loads", csp)
	}
}
