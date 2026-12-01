//go:build integration

package integration_test

import (
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"testing"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
)

var pageURL = regexp.MustCompile(`http://127\.0\.0\.1:\d+/#t=\S+`)

func TestIntegrationConfigPage_startsMiniWhenNoneRunsAndReusesItTheNextTime(t *testing.T) {
	t.Parallel()
	cfg := shortConfigDir(t)
	t.Cleanup(func() { reapDaemons(cfg) })
	settings := config.DefaultConfig()
	settings.DisableAuthBrowserOpen = true
	configtest.WriteConfig(t, cfg, settings)
	writeFakeServer(t, cfg, fakeServerParams{ServerName: "svc", Fixtures: filepath.Join(fixturesDir, "github")})

	first, stderr, code := runCLI(t, cfg, "config", "svc")
	started := daemonPIDs(t, cfg)
	again, _, againCode := runCLI(t, cfg, "config", "svc")

	link := pageURL.FindString(first)
	if code != 0 || link == "" || len(started) != 1 {
		t.Fatalf("mini config = exit %d, %q (stderr %q), %d minis running; want a link and one mini",
			code, first, stderr, len(started))
	}
	page := openConfigPage(t, link)
	page.startSession()
	if tools := page.waitForTools("svc"); len(tools) == 0 {
		t.Error("the page lists no tools for svc")
	}
	if againCode != 0 || pageURL.FindString(again) == "" || !slices.Equal(daemonPIDs(t, cfg), started) {
		t.Errorf("second mini config = exit %d, %q, minis %v; want a new link from the same mini %v",
			againCode, again, daemonPIDs(t, cfg), started)
	}
}

func TestIntegrationConfigPage_aToolDisabledFromThePageLeavesTheAgentsToolList(t *testing.T) {
	t.Parallel()
	cfg := shortConfigDir(t)
	t.Cleanup(func() { reapDaemons(cfg) })
	settings := config.DefaultConfig()
	settings.DisableAuthBrowserOpen = true
	configtest.WriteConfig(t, cfg, settings)
	writeFakeServer(t, cfg, fakeServerParams{ServerName: "svc", Fixtures: filepath.Join(fixturesDir, "github")})
	out, stderr, code := runCLI(t, cfg, "config", "svc")
	link := pageURL.FindString(out)
	if code != 0 || link == "" {
		t.Fatalf("mini config = exit %d, %q (stderr %q); want a link", code, out, stderr)
	}
	page := openConfigPage(t, link)
	page.startSession()
	page.waitForTools("svc")
	agent := connectProxy(t, cfg)
	agent.sendNotification("notifications/initialized", nil)
	waitUntilListed(t, agent, listing{tool: "svc__create_pull_request", listed: true})

	var view struct{ Listed []string }
	status := page.do(pageRequest{
		method: http.MethodPost,
		path:   "/api/apply?server=svc",
		body:   `{"new_tools":"visible","listed":["create_pull_request"]}`,
	}, &view)

	names := proxyToolNames(t, agent)
	if status != http.StatusOK || containsString(names, "svc__create_pull_request") ||
		!containsString(names, "svc__list_issues") {
		t.Errorf("after the page disabled create_pull_request (apply = %d, saved %v), the agent lists %v; "+
			"want list_issues and not create_pull_request", status, view.Listed, names)
	}
}
