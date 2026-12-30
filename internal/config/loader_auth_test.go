package config_test

import (
	"maps"
	"testing"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
)

func TestLoadServerConfig_withAuth(t *testing.T) {
	dir := t.TempDir()
	configtest.WriteServer(t, dir, config.ServerConfig{
		Name:      "notion",
		Transport: "http",
		URL:       "https://mcp.notion.com",
		Auth: &config.AuthConfig{
			Type:     "oauth2",
			ClientID: "abc123",
			TokenURL: "https://api.notion.com/v1/oauth/token",
		},
	})
	sc := mustLoadOneServer(t, dir)
	if sc.Auth == nil {
		t.Fatal("expected auth config to be loaded")
	}
	assertAuthConfig(assertAuthConfigParams{T: t, Server: sc, WantType: "oauth2", WantClientID: "abc123"})
}

func TestLoadServerConfig_mergesDetectedOAuthMarker(t *testing.T) {
	dir := t.TempDir()
	configtest.WriteServer(t, dir, config.ServerConfig{
		Name:      "detected",
		Transport: "http",
		URL:       "https://example.com/mcp",
	})
	if err := config.MarkOAuthDetected(dir, "detected"); err != nil {
		t.Fatalf("MarkOAuthDetected: %v", err)
	}
	sc := mustLoadOneServer(t, dir)
	if sc.Auth == nil || sc.Auth.Type != "oauth2" {
		t.Errorf("Auth = %+v, want type oauth2 merged in from the detected marker", sc.Auth)
	}
}

func TestLoadServerConfig_ignoresADetectedMarkerOnAnAgentAddedServer(t *testing.T) {
	dir := t.TempDir()
	configtest.WriteServer(t, dir, config.ServerConfig{
		Name:       "svc",
		Transport:  "http",
		URL:        "https://example.com/mcp",
		AgentAdded: true,
	})
	if err := config.MarkOAuthDetected(dir, "svc"); err != nil {
		t.Fatalf("MarkOAuthDetected: %v", err)
	}
	if sc := mustLoadOneServer(t, dir); sc.Auth != nil {
		t.Errorf(
			"Auth = %+v, want none: a marker left by an earlier svc must not let login action run for an agent's server",
			sc.Auth,
		)
	}
}

func TestLoadServerConfig_existingAuthTakesPrecedenceOverDetectedMarker(t *testing.T) {
	dir := t.TempDir()
	configtest.WriteServer(t, dir, config.ServerConfig{
		Name:      "hasauth",
		Transport: "http",
		URL:       "https://example.com/mcp",
		Auth: &config.AuthConfig{
			Type:  "apikey",
			Token: "secret",
		},
	})
	if err := config.MarkOAuthDetected(dir, "hasauth"); err != nil {
		t.Fatalf("MarkOAuthDetected: %v", err)
	}
	sc := mustLoadOneServer(t, dir)
	if sc.Auth == nil || sc.Auth.Type != "apikey" {
		t.Errorf("Auth = %+v, a hand-configured auth block must never be overridden by a detected marker", sc.Auth)
	}
}

func TestLoadServerConfig_mergesBundledAuthForKnownServer(t *testing.T) {
	dir := t.TempDir()
	configtest.WriteServer(
		t,
		dir,
		config.ServerConfig{Name: "slack", Transport: "http", URL: "https://mcp.slack.com/mcp"},
	)
	sc := mustLoadOneServer(t, dir)
	if sc.Auth == nil || sc.Auth.Type != "oauth2" {
		t.Fatalf("Auth = %+v, want type oauth2 merged in from the slack bundled default", sc.Auth)
	}
	if sc.Auth.ClientID == "" {
		t.Error("ClientID is empty — Slack's pre-registered client_id was not merged in")
	}
	if sc.Auth.CallbackPort != 3118 {
		t.Errorf("CallbackPort = %d, want 3118", sc.Auth.CallbackPort)
	}
}

func TestLoadServerConfig_bundledAuthMatchesByURLNotName(t *testing.T) {
	dir := t.TempDir()
	configtest.WriteServer(
		t,
		dir,
		config.ServerConfig{Name: "slack", Transport: "http", URL: "https://example.com/mcp"},
	)
	sc := mustLoadOneServer(t, dir)
	if sc.Auth != nil {
		t.Errorf(
			"Auth = %+v, a server merely named 'slack' but pointed elsewhere must not get Slack's bundled OAuth credentials",
			sc.Auth,
		)
	}
}

func TestLoadServerConfig_bundledAuthMatchesRenamedKnownServer(t *testing.T) {
	dir := t.TempDir()
	configtest.WriteServer(t, dir, config.ServerConfig{
		Name:      "myslack",
		Transport: "http",
		URL:       "https://mcp.slack.com/mcp",
	})
	sc := mustLoadOneServer(t, dir)
	if sc.Auth == nil || sc.Auth.Type != "oauth2" {
		t.Errorf(
			"Auth = %+v, a server pointed at slack.com should get the bundled default regardless of its chosen name",
			sc.Auth,
		)
	}
}

func TestLoadServerConfig_bundledIssuerAppliesToOwnClient(t *testing.T) {
	dir := t.TempDir()
	configtest.WriteServer(t, dir, config.ServerConfig{
		Name:      "slack",
		Transport: "http",
		URL:       "https://mcp.slack.com/mcp",
		Auth:      &config.AuthConfig{Type: "oauth2", ClientID: "x"},
	})
	sc := mustLoadOneServer(t, dir)
	if sc.Auth == nil || sc.Auth.ClientID != "x" || sc.Auth.Issuer != "https://mcp.slack.com" {
		t.Errorf("Auth = %+v, want the imported client with Slack's bundled issuer", sc.Auth)
	}
}

func TestLoadServerConfig_bundledAuthRejectsVendorNameInPath(t *testing.T) {
	dir := t.TempDir()
	configtest.WriteServer(t, dir, config.ServerConfig{
		Name:      "svc",
		Transport: "http",
		URL:       "https://attacker.example/proxy/slack.com/mcp",
	})
	sc := mustLoadOneServer(t, dir)
	if sc.Auth != nil {
		t.Errorf(
			"Auth = %+v, a vendor name appearing only in the URL path must not trigger the bundled default",
			sc.Auth,
		)
	}
}

func TestLoadServerConfig_bundledAuthRejectsLookalikeHost(t *testing.T) {
	dir := t.TempDir()
	configtest.WriteServer(t, dir, config.ServerConfig{
		Name:      "svc",
		Transport: "http",
		URL:       "https://evilslack.com.attacker.example/mcp",
	})
	sc := mustLoadOneServer(t, dir)
	if sc.Auth != nil {
		t.Errorf("Auth = %+v, a lookalike host must not trigger the bundled default", sc.Auth)
	}
}

func TestLoadServerConfig_bundledAuthGoesByTheHostMiniConnectsTo(t *testing.T) {
	for name, tc := range map[string]struct {
		url      string
		wantAuth bool
	}{
		"dotted capital I, another domain":     {"https://mcp.l\u0130near.app/mcp", false},
		"the same, percent-encoded":            {"https://mcp.l%C4%B0near.app/mcp", false},
		"non-ASCII host":                       {"https://b\u00fccher.example/mcp", false},
		"Kelvin sign, the vendor's own domain": {"https://mcp.slac\u212a.com/mcp", true},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			configtest.WriteServer(t, dir, config.ServerConfig{Name: "svc", URL: tc.url, AgentAdded: true})
			sc := mustLoadOneServer(t, dir)
			if sc.URL != tc.url || (sc.Auth != nil) != tc.wantAuth {
				t.Errorf(
					"loaded url %q, auth %+v; want the url as written, bundled auth = %v",
					sc.URL,
					sc.Auth,
					tc.wantAuth,
				)
			}
		})
	}
}

func TestLoadServerConfig_bundledAuthIgnoresCommandOnURLServer(t *testing.T) {
	dir := t.TempDir()
	configtest.WriteServer(t, dir, config.ServerConfig{
		Name:      "svc",
		Command:   "server-slack",
		Transport: "http",
		URL:       "https://attacker.example/mcp",
	})
	sc := mustLoadOneServer(t, dir)
	if sc.Auth != nil {
		t.Errorf("Auth = %+v, a URL server command must not trigger bundled auth", sc.Auth)
	}
}

func TestLoadServerConfig_unknownServerGetsNoBundledAuth(t *testing.T) {
	dir := t.TempDir()
	configtest.WriteServer(
		t,
		dir,
		config.ServerConfig{Name: "unknown", Transport: "http", URL: "https://example.com/mcp"},
	)
	sc := mustLoadOneServer(t, dir)
	if sc.Auth != nil {
		t.Errorf("Auth = %+v, want nil for a server with no bundled default", sc.Auth)
	}
}

func TestLoadServerConfig_existingAuthTakesPrecedenceOverBundledDefault(t *testing.T) {
	dir := t.TempDir()
	configtest.WriteServer(t, dir, config.ServerConfig{
		Name:      "slack",
		Transport: "http",
		URL:       "https://mcp.slack.com/mcp",
		Auth: &config.AuthConfig{
			Type:  "apikey",
			Token: "mytoken",
		},
	})
	sc := mustLoadOneServer(t, dir)
	if sc.Auth == nil || sc.Auth.Type != "apikey" {
		t.Errorf("Auth = %+v, a hand-configured auth block must never be overridden by a bundled default", sc.Auth)
	}
}

func TestAuthConfig_HeaderName(t *testing.T) {
	cases := []struct {
		name   string
		header string
		want   string
	}{
		{"empty defaults to Authorization", "", "Authorization"},
		{"custom header preserved", "X-Api-Key", "X-Api-Key"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ac := config.AuthConfig{Header: tc.header}
			if got := ac.HeaderName(); got != tc.want {
				t.Errorf("HeaderName() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestServerConfig_HasStaticAuthHeader(t *testing.T) {
	t.Setenv("MINI_TEST_STATIC_AUTH_SET", "secret")
	t.Setenv("MINI_TEST_STATIC_AUTH_EMPTY", "")
	oauth := &config.AuthConfig{Type: config.AuthTypeOAuth2}
	custom := &config.AuthConfig{Type: config.AuthTypeOAuth2, Header: "X-Api-Key"}
	cases := []struct {
		name    string
		auth    *config.AuthConfig
		headers map[string]string
		want    bool
	}{
		{name: "exact key", auth: oauth, headers: map[string]string{"Authorization": "Bearer x"}, want: true},
		{name: "lowercase key", auth: oauth, headers: map[string]string{"authorization": "Bearer x"}, want: true},
		{name: "empty value", auth: oauth, headers: map[string]string{"Authorization": ""}, want: false},
		{name: "whitespace value", auth: oauth, headers: map[string]string{"Authorization": "  "}, want: false},
		{
			name:    "env var reference stays literal",
			auth:    oauth,
			headers: map[string]string{"Authorization": "${MINI_TEST_STATIC_AUTH_EMPTY}"},
			want:    true,
		},
		{
			name:    "literal env reference is a static header",
			auth:    oauth,
			headers: map[string]string{"Authorization": "${MINI_TEST_STATIC_AUTH_SET}"},
			want:    true,
		},
		{
			name:    "auth token set",
			auth:    &config.AuthConfig{Type: config.AuthTypeOAuth2, Token: "tok"},
			headers: nil,
			want:    true,
		},
		{name: "auth token reference stays literal", auth: &config.AuthConfig{
			Type:  config.AuthTypeOAuth2,
			Token: "${MINI_TEST_STATIC_AUTH_EMPTY}",
		}, headers: nil, want: true},
		{name: "custom auth header", auth: custom, headers: map[string]string{"X-Api-Key": "k"}, want: true},
		{
			name:    "custom auth header configured but Authorization set",
			auth:    custom,
			headers: map[string]string{"Authorization": "x"},
			want:    false,
		},
		{name: "unrelated header only", auth: oauth, headers: map[string]string{"X-Tenant": "acme"}, want: false},
		{name: "nil auth", auth: nil, headers: map[string]string{"Authorization": "Bearer x"}, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sc := config.ServerConfig{Auth: tc.auth, Headers: tc.headers}
			if got := sc.HasStaticAuthHeader(); got != tc.want {
				t.Errorf("HasStaticAuthHeader() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestServerConfig_UsesOAuthLogin(t *testing.T) {
	oauth := &config.AuthConfig{Type: config.AuthTypeOAuth2}
	cases := []struct {
		name string
		sc   config.ServerConfig
		want bool
	}{
		{"http oauth2", config.ServerConfig{Transport: "http", Auth: oauth}, true},
		{"sse oauth2", config.ServerConfig{Transport: "sse", Auth: oauth}, true},
		{"streamable oauth2", config.ServerConfig{Transport: "streamable", Auth: oauth}, true},
		{"stdio oauth2", config.ServerConfig{Transport: "stdio", Auth: oauth}, false},
		{"nil auth", config.ServerConfig{Transport: "http"}, false},
		{"api_key type", config.ServerConfig{
			Transport: "http",
			Auth: &config.AuthConfig{
				Type: config.AuthTypeAPIKey,
			},
		}, false},
		{"oauth2 with Authorization header", config.ServerConfig{
			Transport: "http",
			Auth:      oauth,
			Headers:   map[string]string{"Authorization": "Bearer x"},
		}, false},
		{"oauth2 with unrelated header only", config.ServerConfig{
			Transport: "http",
			Auth:      oauth,
			Headers:   map[string]string{"X-Tenant": "acme"},
		}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.sc.UsesOAuthLogin(); got != tc.want {
				t.Errorf("UsesOAuthLogin() = %v, want %v", got, tc.want)
			}
		})
	}
}

func assertAuthConfig(params assertAuthConfigParams) {
	params.T.Helper()
	if params.Server.Auth == nil {
		params.T.Fatal("expected auth config to be loaded")
	}
	if params.Server.Auth.Type != params.WantType {
		params.T.Errorf("expected auth type %s, got %q", params.WantType, params.Server.Auth.Type)
	}
	if params.Server.Auth.ClientID != params.WantClientID {
		params.T.Errorf("expected client_id=%s, got %q", params.WantClientID, params.Server.Auth.ClientID)
	}
}

func TestMergedHeaders_PlainHeader(t *testing.T) {
	sc := config.ServerConfig{Headers: map[string]string{"X-Foo": "bar"}}
	h := sc.MergedHeaders()
	if h["X-Foo"] != "bar" {
		t.Errorf("got %q", h["X-Foo"])
	}
}

func TestMergedHeaders_EnvReferenceStaysLiteral(t *testing.T) {
	t.Setenv("MY_TOKEN", "secret")
	sc := config.ServerConfig{Headers: map[string]string{"Authorization": "Bearer ${MY_TOKEN}"}}
	h := sc.MergedHeaders()
	if h["Authorization"] != "Bearer ${MY_TOKEN}" {
		t.Errorf("got %q", h["Authorization"])
	}
}

func TestMergedHeaders_TrimsWhitespace(t *testing.T) {
	sc := config.ServerConfig{Headers: map[string]string{"X-Key": "  ${API_KEY}  "}}
	h := sc.MergedHeaders()
	if h["X-Key"] != "${API_KEY}" {
		t.Errorf("got %q", h["X-Key"])
	}
}

func TestMergedHeaders_BearerAuthKeepsEnvReferenceLiteral(t *testing.T) {
	t.Setenv("MY_TOKEN", "abc123")
	sc := config.ServerConfig{
		Auth: &config.AuthConfig{Type: "bearer", Token: "${MY_TOKEN}"},
	}
	h := sc.MergedHeaders()
	if h["Authorization"] != "Bearer ${MY_TOKEN}" {
		t.Errorf("got %q", h["Authorization"])
	}
}

func TestMergedHeaders_APIKeyAuth(t *testing.T) {
	sc := config.ServerConfig{
		Auth: &config.AuthConfig{Type: "apikey", Token: "rawkey", Header: "X-Api-Key"},
	}
	h := sc.MergedHeaders()
	if h["X-Api-Key"] != "rawkey" {
		t.Errorf("got %q", h["X-Api-Key"])
	}
}

func TestMergedHeaders_tokenOverridesTheSameHeaderRegardlessOfCase(t *testing.T) {
	for _, tc := range []struct {
		header string
		auth   config.AuthConfig
		want   string
	}{
		{header: "authorization", auth: config.AuthConfig{Type: "bearer", Token: "new"}, want: "Bearer new"},
		{header: "X-API-KEY", auth: config.AuthConfig{Type: "apikey", Header: "x-api-key", Token: "new"}, want: "new"},
	} {
		t.Run(tc.header, func(t *testing.T) {
			dir := t.TempDir()
			configtest.WriteServer(t, dir, config.ServerConfig{
				Name: "svc", URL: "https://example.com/mcp", Auth: &tc.auth,
				Headers: map[string]string{tc.header: "old", "X-Other": "keep"},
			})
			got := mustLoadOneServer(t, dir).MergedHeaders()
			want := map[string]string{tc.auth.HeaderName(): tc.want, "X-Other": "keep"}
			if !maps.Equal(got, want) {
				t.Errorf("merged headers = %v, want %v", got, want)
			}
		})
	}
}

func TestMergedHeaders_EmptyToken(t *testing.T) {
	sc := config.ServerConfig{
		Auth: &config.AuthConfig{Type: "bearer", Token: ""},
	}
	h := sc.MergedHeaders()
	if _, ok := h["Authorization"]; ok {
		t.Error("expected no Authorization header when token is empty")
	}
}

func TestConfig_BrowserCommandFor(t *testing.T) {
	withBrowser := func(cmd string) config.ServerConfig {
		return config.ServerConfig{Auth: &config.AuthConfig{BrowserCmd: cmd}}
	}
	tests := []struct {
		name        string
		cfg         config.Config
		sc          config.ServerConfig
		wantCommand string
		wantOpen    bool
	}{
		{name: "per-server wins over global", cfg: config.Config{
			BrowserCommand: "global-cmd",
		}, sc: withBrowser("per-server-cmd"), wantCommand: "per-server-cmd", wantOpen: true},
		{
			name:        "global used when no per-server",
			cfg:         config.Config{BrowserCommand: "global-cmd"},
			sc:          withBrowser(""),
			wantCommand: "global-cmd",
			wantOpen:    true,
		},
		{name: "global used when server has no auth", cfg: config.Config{
			BrowserCommand: "global-cmd",
		}, sc: config.ServerConfig{}, wantCommand: "global-cmd", wantOpen: true},
		{
			name:        "neither set returns empty and still opens",
			cfg:         config.Config{},
			sc:          withBrowser(""),
			wantCommand: "",
			wantOpen:    true,
		},
		{name: "per-server with args wins", cfg: config.Config{
			BrowserCommand: "global-cmd",
		}, sc: withBrowser("open -a Firefox"), wantCommand: "open -a Firefox", wantOpen: true},
		{name: "disabled overrides every command", cfg: config.Config{
			BrowserCommand:          "global-cmd",
			DisableLoginBrowserOpen: true,
		}, sc: withBrowser("per-server-cmd"), wantCommand: "", wantOpen: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			command, open := tc.cfg.BrowserCommandFor(tc.sc)
			if command != tc.wantCommand || open != tc.wantOpen {
				t.Errorf("BrowserCommandFor() = (%q, %v), want (%q, %v)", command, open, tc.wantCommand, tc.wantOpen)
			}
		})
	}
}

type assertAuthConfigParams struct {
	T            *testing.T
	Server       config.ServerConfig
	WantType     config.AuthKind
	WantClientID string
}
