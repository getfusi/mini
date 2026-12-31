//go:build integration

package integration_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
)

var pageURL = regexp.MustCompile(`http://127\.0\.0\.1:\d+/#t=\S+`)

func TestIntegrationConfigPage_startsMiniWhenNoneRunsAndReusesItTheNextTime(t *testing.T) {
	t.Parallel()
	cfg := shortConfigDir(t)
	settings := config.DefaultConfig()
	settings.DisableLoginBrowserOpen = true
	configtest.WriteConfig(t, cfg, settings)
	writeFakeServer(t, cfg, fakeServerParams{ServerName: "svc", Fixtures: filepath.Join(fixturesDir, "github")})

	first, stderr, code := runCLI(t, cfg, "config", "svc")
	started := daemonPIDs(cfg)
	again, _, againCode := runCLI(t, cfg, "config", "svc")

	link := pageURL.FindString(first)
	if code != 0 || link == "" || len(started) != 1 {
		t.Fatalf("mini config = exit %d, %q (stderr %q), %d minis running; want a link and one mini",
			code, first, stderr, len(started))
	}
	page := openConfigPage(t, link)
	page.startSession()
	if tools := page.waitForTools(); len(tools) == 0 {
		t.Error("the page lists no tools for svc")
	}
	if againCode != 0 || pageURL.FindString(again) == "" || !slices.Equal(daemonPIDs(cfg), started) {
		t.Errorf("second mini config = exit %d, %q, minis %v; want a new link from the same mini %v",
			againCode, again, daemonPIDs(cfg), started)
	}
}

func TestIntegrationConfigPage_aToolDisabledFromThePageLeavesTheAgentsToolList(t *testing.T) {
	t.Parallel()
	cfg := shortConfigDir(t)
	settings := config.DefaultConfig()
	settings.DisableLoginBrowserOpen = true
	configtest.WriteConfig(t, cfg, settings)
	writeFakeServer(t, cfg, fakeServerParams{ServerName: "svc", Fixtures: filepath.Join(fixturesDir, "github")})
	out, stderr, code := runCLI(t, cfg, "config", "svc")
	link := pageURL.FindString(out)
	if code != 0 || link == "" {
		t.Fatalf("mini config = exit %d, %q (stderr %q); want a link", code, out, stderr)
	}
	page := openConfigPage(t, link)
	page.startSession()
	page.waitForTools()
	agent := connectProxy(t, cfg)
	agent.sendNotification("notifications/initialized", nil)
	waitUntilListed(t, agent, listing{tool: "svc__create_pull_request", listed: true})

	var view struct{ Permissions config.PermissionsConfig }
	status := page.do(pageRequest{
		method: http.MethodPost,
		path:   "/api/apply",
		body:   `{"tools":{"create_pull_request":"disabled"},"loaded":{"new_tools":"enabled","tools":{}}}`,
	}, &view)

	names := listedToolNames(t, agent)
	if status != http.StatusOK || containsString(names, "svc__create_pull_request") ||
		!containsString(names, "svc__list_issues") {
		t.Errorf("after the page disabled create_pull_request (apply = %d, saved %+v), the agent lists %v; "+
			"want list_issues and not create_pull_request", status, view.Permissions, names)
	}
}

func TestIntegrationConfigPage_tryItUsesTheFolderOfItsOwnLink(t *testing.T) {
	cfg, alpha, beta := shortConfigDir(t), t.TempDir(), makeConfigPageFolder(t)
	startConfigPageDaemon(t, cliFolders{Config: cfg, Working: alpha})
	betaLink := configPageLinkIn(t, cliFolders{Config: cfg, Working: beta})
	alphaLink := configPageLinkIn(t, cliFolders{Config: cfg, Working: alpha})
	page := openConfigPage(t, betaLink)
	page.startSession()
	openConfigPage(t, alphaLink).startSession()
	page.waitForTools()
	body := fmt.Sprintf(`{"tool":"get_item","folder":%q}`, alpha)
	tryItem := pageRequest{method: http.MethodPost, path: "/api/call", body: body}
	var reply json.RawMessage
	if status := page.do(tryItem, &reply); status != http.StatusOK {
		t.Fatalf("Try it = HTTP %d: %s", status, reply)
	}
	requireCallsServedIn(t, beta, 1)
	requireCallsServedIn(t, alpha, 0)
	t.Run("folder access denied", func(t *testing.T) {
		deniedPage := *page
		deniedPage.t = t
		checkConfigPageFolderDenied(&deniedPage, tryItem, beta)
		requireCallsServedIn(t, beta, 1)
		requireCallsServedIn(t, alpha, 0)
	})
}

func startConfigPageDaemon(t *testing.T, folders cliFolders) {
	t.Helper()
	settings := config.DefaultConfig()
	settings.DisableLoginBrowserOpen = true
	configtest.WriteConfig(t, folders.Config, settings)
	configtest.WriteServer(t, folders.Config, serverLoggingCallsInItsFolder(t))
	connectIn(t, folders.Config, folders.Working)
}

func makeConfigPageFolder(t *testing.T) string {
	t.Helper()
	folder, err := os.MkdirTemp(t.TempDir(), "beta 100% é")
	if err != nil {
		t.Fatal(err)
	}
	return folder
}

func checkConfigPageFolderDenied(page *configPage, req pageRequest, folder string) {
	t := page.t
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root can still open a folder with mode 000")
	}
	if err := os.Chmod(folder, 0); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := os.Chmod(folder, 0o700); err != nil {
			t.Error(err)
		}
	}()
	var reply struct{ Error, Message string }
	status := page.do(req, &reply)
	if status != http.StatusBadGateway || reply.Error != "call_failed" ||
		!strings.Contains(reply.Message, folder) ||
		!strings.Contains(reply.Message, "running mini isn't allowed to open") ||
		!strings.Contains(reply.Message, "Run `mini daemon restart` in a terminal") {
		t.Fatalf("Try it with a forbidden folder = HTTP %d, %q: %q; want the folder and terminal restart advice",
			status, reply.Error, reply.Message)
	}
}

func configPageLinkIn(t *testing.T, folders cliFolders) string {
	t.Helper()
	out, stderr, code := runCLIIn(t, folders, "config", "svc")
	if link := pageURL.FindString(out); code == 0 && link != "" {
		return link
	}
	t.Fatalf("mini config = exit %d (stderr %q); want a link", code, stderr)
	return ""
}

type configPage struct {
	t      *testing.T
	origin string
	entry  string
	bearer string
}

func openConfigPage(t *testing.T, link string) *configPage {
	t.Helper()
	parsed, err := url.Parse(link)
	if err != nil {
		t.Fatalf("config page link %q: %v", link, err)
	}
	fragment, err := url.ParseQuery(parsed.Fragment)
	if err != nil {
		t.Fatalf("config page link %q: fragment: %v", link, err)
	}
	return &configPage{t: t, origin: "http://" + parsed.Host, entry: fragment.Get("t")}
}

func (p *configPage) startSession() {
	p.t.Helper()
	var session struct{ Bearer string }
	body := `{"entry":"` + p.entry + `"}` // the entry token is base64url, so it needs no escaping
	if status := p.do(
		pageRequest{method: http.MethodPost, path: "/api/session", body: body},
		&session,
	); status != http.StatusOK {
		p.t.Fatalf("POST /api/session = %d, want a session", status)
	}
	p.bearer = session.Bearer
}

// waitForTools polls, as the page does, since the server reconnects after the login.
func (p *configPage) waitForTools() []string {
	p.t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		var view struct {
			State string
			Tools []struct{ Name string }
		}
		status := p.do(pageRequest{method: http.MethodGet, path: "/api/server"}, &view)
		if status == http.StatusOK && view.State == "ready" {
			names := make([]string, 0, len(view.Tools))
			for _, tool := range view.Tools {
				names = append(names, tool.Name)
			}
			return names
		}
		if time.Now().After(deadline) {
			p.t.Fatalf("GET /api/server = %d %s after 30s, want ready", status, view.State)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

type pageRequest struct{ method, path, body string }

func (p *configPage) do(r pageRequest, into any) int {
	p.t.Helper()
	req, err := http.NewRequest(r.method, p.origin+r.path, strings.NewReader(r.body))
	if err != nil {
		p.t.Fatal(err)
	}
	req.Header.Set("Origin", p.origin)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+p.bearer)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		p.t.Fatal(err)
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(into); err != nil {
		p.t.Fatalf("%s %s: decode: %v", r.method, r.path, err)
	}
	return resp.StatusCode
}
