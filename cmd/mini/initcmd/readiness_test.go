//go:build test

package initcmd

import (
	"reflect"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/getfusi/mini/internal/auth/authtest"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
)

func TestServerStatuses(t *testing.T) {
	dir := t.TempDir()
	oauth := func(name, clientID string) config.ServerConfig {
		return config.ServerConfig{
			Name:      name,
			Transport: "http",
			URL:       "https://" + name + ".example.com/mcp",
			Auth:      &config.AuthConfig{Type: config.AuthTypeOAuth2, ClientID: clientID},
		}
	}
	for _, sc := range []config.ServerConfig{
		oauth("login", ""), oauth("loggedin", ""), oauth("moved", ""), oauth("noregistration", ""), oauth("ownapp", "my-app"),
		oauth("appplaceholder", clientIDPlaceholder),
		{Name: "plain", Transport: "http", URL: "https://plain.example.com/mcp"},
		{Name: "refused", Transport: "http", URL: "https://refused.example.com/mcp"},
		{
			Name: "github", Transport: "http", URL: "https://api.githubcopilot.com/mcp/",
			Auth: &config.AuthConfig{Type: config.AuthTypeOAuth2},
		},
		{Name: "wrongkey", Transport: "http", URL: "https://wrongkey.example.com/mcp", Headers: map[string]string{"Authorization": "Bearer wrong"}},
		{Name: "keyed", Transport: "http", URL: "https://keyed.example.com/mcp", Headers: map[string]string{"Authorization": "Bearer ${KEY}"}},
		{
			Name: "tokenplaceholder", Transport: "http", URL: "https://tokenplaceholder.example.com/mcp",
			Headers: map[string]string{"Authorization": "Bearer " + tokenPlaceholder},
		},
		{Name: "agentadded", Transport: "http", URL: "https://agentadded.example.com/mcp", AgentAdded: true, Headers: map[string]string{"X-Api-Key": "wrong"}},
		{Name: "local", Command: "run"},
		{Name: "off", Command: "run", Enabled: new(false)},
		{Name: "unset", Transport: "http", URL: "https://unset.example.com/mcp", Headers: map[string]string{"Authorization": "Bearer ${MINI_TEST_UNSET}"}},
	} {
		configtest.WriteServer(t, dir, sc)
	}
	valid := &oauth2.Token{AccessToken: "t", Expiry: time.Now().Add(time.Hour)}
	authtest.SaveToken(
		t,
		authtest.TokenFile{ConfigDir: dir, ServerName: "loggedin", Server: oauth("loggedin", ""), Token: valid},
	)
	madeForOldURL := oauth("moved", "")
	madeForOldURL.URL = "https://old.example.com/mcp"
	authtest.SaveToken(t, authtest.TokenFile{ConfigDir: dir, ServerName: "moved", Server: madeForOldURL, Token: valid})
	t.Setenv("KEY", "synthetic")

	statuses, err := ServerStatuses(dir, CheckFindings{
		NoSelfRegistration: map[string]bool{"noregistration": true, "ownapp": true, "loggedin": true},
		NeedsCredential:    map[string]bool{"refused": true, "wrongkey": true, "agentadded": true},
	})

	want := []ServerStatus{
		{Name: "agentadded", URL: "https://agentadded.example.com/mcp", Readiness: TokenRefusedState{}},
		{Name: "appplaceholder", URL: "https://appplaceholder.example.com/mcp", Readiness: NeedsOwnAppState{}},
		{Name: "github", URL: "https://api.githubcopilot.com/mcp/", Readiness: NeedsTokenState{}},
		{Name: "keyed", URL: "https://keyed.example.com/mcp", Readiness: ReadyState{}},
		{Name: "local", Readiness: ReadyState{}},
		{Name: "loggedin", URL: "https://loggedin.example.com/mcp", Readiness: ReadyState{}},
		{Name: "login", URL: "https://login.example.com/mcp", Readiness: NeedsLoginState{}},
		{Name: "moved", URL: "https://moved.example.com/mcp", Readiness: NeedsLoginState{}},
		{Name: "noregistration", URL: "https://noregistration.example.com/mcp", Readiness: NeedsTokenState{}},
		{Name: "ownapp", URL: "https://ownapp.example.com/mcp", Readiness: NeedsLoginState{}},
		{Name: "plain", URL: "https://plain.example.com/mcp", Readiness: ReadyState{}},
		{Name: "refused", URL: "https://refused.example.com/mcp", Readiness: NeedsTokenState{}},
		{Name: "tokenplaceholder", URL: "https://tokenplaceholder.example.com/mcp", Readiness: NeedsTokenState{}},
		{
			Name:      "unset",
			URL:       "https://unset.example.com/mcp",
			Readiness: NeedsEnvState{Names: []string{"MINI_TEST_UNSET"}},
		},
		{Name: "wrongkey", URL: "https://wrongkey.example.com/mcp", Readiness: TokenRefusedState{}},
	}
	if err != nil || !reflect.DeepEqual(statuses, want) {
		t.Errorf("statuses = %+v, %v\nwant %+v", statuses, err, want)
	}
}

func TestServerStatusStep_aMissingVariableOrRefusedToken_getsMiniStatussRemedy(t *testing.T) {
	for _, tc := range []struct {
		readiness Readiness
		want      string
	}{
		{NeedsEnvState{Names: []string{"SMOKE_TOKEN"}}, "needs SMOKE_TOKEN, which isn't set; " +
			"export SMOKE_TOKEN and run `mini daemon restart`, or write it into s.yaml"},
		{TokenRefusedState{}, "turned mini away (401): check the token in s.yaml"},
	} {
		if got := (ServerStatus{Readiness: tc.readiness}).Step("s.yaml", "mini login s"); got != tc.want {
			t.Errorf("%T step = %q, want %q", tc.readiness, got, tc.want)
		}
	}
}

func TestServerStatusStepZeroReadinessNeedsNoStep(t *testing.T) {
	if got := (ServerStatus{}).Step("server.yaml", "mini login server"); got != "" {
		t.Errorf("zero status step = %q, want none", got)
	}
}
