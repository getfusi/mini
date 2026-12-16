//go:build test

package provider_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/getfusi/mini/internal/auth/provider"
	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/testutil"
	"github.com/getfusi/mini/internal/transport"
)

func TestRefreshAuthorization_deadRefreshToken_notResentUntilTokenChanges(t *testing.T) {
	f := newProviderFixture(t, providerSetup{Token: storedToken(time.Time{})})
	f.endpoint.RespondWith(http.StatusBadRequest, `{"error":"invalid_grant"}`)

	_, err := f.provider.RefreshAuthorization(context.Background(), "Bearer stored-access")
	if !errors.Is(err, transport.ErrReauthRequired) {
		t.Fatalf("first call: want ErrReauthRequired, got: %v", err)
	}
	hitsAfterFirst := f.endpoint.Hits.Load()
	if hitsAfterFirst == 0 {
		t.Fatal("first call must reach the token endpoint")
	}

	for range 3 {
		_, err = f.provider.RefreshAuthorization(context.Background(), "Bearer stored-access")
		if !errors.Is(err, transport.ErrReauthRequired) || !strings.Contains(err.Error(), "invalid_grant") {
			t.Fatalf("subsequent call: want the original reauth error, got: %v", err)
		}
	}
	if hits := f.endpoint.Hits.Load(); hits != hitsAfterFirst {
		t.Errorf(
			"endpoint hits after subsequent calls = %d, want %d: a dead refresh token must not be re-sent",
			hits,
			hitsAfterFirst,
		)
	}
}

func TestRefreshAuthorization_transient503_doesNotBlockRetry(t *testing.T) {
	f := newProviderFixture(t, providerSetup{Token: storedToken(time.Time{})})
	f.endpoint.Status.Store(http.StatusServiceUnavailable)

	_, err := f.provider.RefreshAuthorization(context.Background(), "Bearer stored-access")
	if err == nil {
		t.Fatal("expected transient error")
	}
	if errors.Is(err, transport.ErrReauthRequired) {
		t.Fatalf("503 must not be classified as needing re-auth: %v", err)
	}
	hitsAfterFirst := f.endpoint.Hits.Load()

	_, err = f.provider.RefreshAuthorization(context.Background(), "Bearer stored-access")
	if err == nil {
		t.Fatal("expected transient error on second call")
	}
	if errors.Is(err, transport.ErrReauthRequired) {
		t.Fatalf("503 must not be classified as needing re-auth: %v", err)
	}
	if hits := f.endpoint.Hits.Load(); hits <= hitsAfterFirst {
		t.Errorf("endpoint hits = %d, want > %d: transient failure must not block retries", hits, hitsAfterFirst)
	}
}

func TestRefreshAuthorization_newTokenFromMiniAuth_clearsDeadRefreshBlock(t *testing.T) {
	f := newProviderFixture(t, providerSetup{Token: storedToken(time.Time{})})
	f.endpoint.RespondWith(http.StatusBadRequest, `{"error":"invalid_grant"}`)

	_, err := f.provider.RefreshAuthorization(context.Background(), "Bearer stored-access")
	if !errors.Is(err, transport.ErrReauthRequired) {
		t.Fatalf("first call: want ErrReauthRequired, got: %v", err)
	}
	hitsAfterDead := f.endpoint.Hits.Load()

	fresh := &oauth2.Token{AccessToken: "fresh-access", RefreshToken: "fresh-refresh"}
	saveLoginFor(t, f.params, fresh)
	f.endpoint.ClearOverride()

	got, err := f.provider.RefreshAuthorization(context.Background(), "Bearer stored-access")
	if err != nil {
		t.Fatalf("adoption call: %v", err)
	}
	if got != "Bearer fresh-access" {
		t.Errorf("adoption call = %q, want Bearer fresh-access", got)
	}

	got, err = f.provider.RefreshAuthorization(context.Background(), "Bearer fresh-access")
	if err != nil {
		t.Fatalf("refresh after adoption: %v", err)
	}
	if got != "Bearer new-access" {
		t.Errorf("refresh after adoption = %q, want Bearer new-access", got)
	}
	if hits := f.endpoint.Hits.Load(); hits <= hitsAfterDead {
		t.Errorf("endpoint hits = %d, want > %d (new refresh token must not be blocked)", hits, hitsAfterDead)
	}
	f.endpoint.Mu.Lock()
	defer f.endpoint.Mu.Unlock()
	if f.endpoint.LastRefresh != "fresh-refresh" {
		t.Errorf("refresh token sent = %q, want the newly stored fresh-refresh", f.endpoint.LastRefresh)
	}
}

func TestRefreshAuthorization_reauthReturnsSameRefreshToken_clearsDeadRefreshBlock(t *testing.T) {
	f := newProviderFixture(t, providerSetup{Token: storedToken(time.Time{})})
	f.endpoint.RespondWith(http.StatusBadRequest, `{"error":"invalid_client"}`)
	if _, err := f.provider.RefreshAuthorization(
		context.Background(),
		"Bearer stored-access",
	); !errors.Is(
		err,
		transport.ErrReauthRequired,
	) {
		t.Fatalf("first call: want ErrReauthRequired, got: %v", err)
	}
	sameRefresh := &oauth2.Token{AccessToken: "fresh-access", RefreshToken: "stored-refresh"}
	saveLoginFor(t, f.params, sameRefresh)
	f.endpoint.ClearOverride()
	if _, err := f.provider.RefreshAuthorization(context.Background(), "Bearer stored-access"); err != nil {
		t.Fatalf("adoption call: %v", err)
	}
	got, err := f.provider.RefreshAuthorization(context.Background(), "Bearer fresh-access")
	if err != nil {
		t.Fatalf("refresh after re-auth with the same refresh token: %v", err)
	}
	if got != "Bearer new-access" {
		t.Errorf("refresh = %q, want Bearer new-access", got)
	}
}

func TestAuthorization_expiredTokenWithDeadRefreshToken_notResent(t *testing.T) {
	epoch := clock.NewFake().Now()
	f := newProviderFixture(t, providerSetup{Token: storedToken(epoch.Add(-time.Minute))})
	f.endpoint.RespondWith(http.StatusBadRequest, `{"error":"invalid_grant"}`)
	if _, err := f.provider.Authorization(context.Background()); !errors.Is(err, transport.ErrReauthRequired) {
		t.Fatalf("first call: want ErrReauthRequired, got: %v", err)
	}
	hitsAfterFirst := f.endpoint.Hits.Load()
	for range 3 {
		if _, err := f.provider.Authorization(context.Background()); !errors.Is(err, transport.ErrReauthRequired) {
			t.Fatalf("subsequent call: want ErrReauthRequired, got: %v", err)
		}
	}
	if hits := f.endpoint.Hits.Load(); hits != hitsAfterFirst {
		t.Errorf(
			"endpoint hits = %d, want %d: an expired token must not re-send a dead refresh token",
			hits,
			hitsAfterFirst,
		)
	}
}

func TestRegistryLoginRevoked_holdsFromARejectedRefreshTokenUntilANewLoginIsCommitted(t *testing.T) {
	f := newProviderFixture(t, providerSetup{Token: storedToken(time.Time{})})
	registry := provider.NewRegistry()
	t.Cleanup(registry.Close)
	p, err := registry.GetOrCreate(f.params)
	if err != nil {
		t.Fatal(err)
	}
	if registry.LoginRevoked("srv") {
		t.Fatal("LoginRevoked before any refresh, want false")
	}

	f.endpoint.Status.Store(http.StatusServiceUnavailable)
	p.RefreshAuthorization(context.Background(), "Bearer stored-access") //nolint:errcheck // judged by LoginRevoked
	if registry.LoginRevoked("srv") {
		t.Error("LoginRevoked after a 503 from the token endpoint, want false: the next refresh may work")
	}
	f.endpoint.Status.Store(http.StatusOK)
	f.endpoint.RespondWith(http.StatusBadRequest, `{"error":"invalid_grant"}`)
	p.RefreshAuthorization(context.Background(), "Bearer stored-access") //nolint:errcheck // judged by LoginRevoked
	if !registry.LoginRevoked("srv") {
		t.Error("LoginRevoked after invalid_grant, want true: only a new login brings srv back")
	}

	fresh := loginFor(t, f.params, &oauth2.Token{AccessToken: "fresh-access", RefreshToken: "fresh-refresh"})
	if err := registry.CommitAuthorizedToken(f.params, fresh); err != nil {
		t.Fatal(err)
	}
	if registry.LoginRevoked("srv") {
		t.Error("LoginRevoked after mini login committed a new login, want false")
	}
	if registry.LoginRevoked("other") {
		t.Error("LoginRevoked for a server with no provider, want false")
	}
}

func TestRegistryLoginRevoked_answersAtOnceWhileARefreshWaitsOnTheTokenEndpoint(t *testing.T) {
	f := newProviderFixture(t, providerSetup{Token: storedToken(time.Time{})})
	registry := provider.NewRegistry()
	t.Cleanup(registry.Close)
	p, err := registry.GetOrCreate(f.params)
	if err != nil {
		t.Fatal(err)
	}
	received, release := f.endpoint.HoldNextRequest()
	refreshed := make(chan struct{})
	go func() {
		defer close(refreshed)
		p.RefreshAuthorization(context.Background(), "Bearer stored-access") //nolint:errcheck // only its lock matters
	}()
	<-received
	t.Cleanup(func() { release(); <-refreshed })

	answered := make(chan bool, 1)
	go func() { answered <- registry.LoginRevoked("srv") }()

	select {
	case revoked := <-answered:
		if revoked {
			t.Error("LoginRevoked during a refresh = true, want false: nothing was rejected")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("LoginRevoked waited on the refresh in flight; mini status would time out behind it")
	}
}

func TestRefreshAuthorization_aRefreshTokenAnotherProcessRenewedWith_takesUpItsLogin(t *testing.T) {
	endpoint := newRotatingTokenEndpoint(t)
	params := provider.Params{
		AuthConfig: &config.AuthConfig{Type: config.AuthTypeOAuth2, ClientID: "cid", TokenURL: endpoint.url},
		ConfigDir:  t.TempDir(), ServerName: "srv", ServerURL: testServerURL,
	}
	saveLoginFor(t, params, storedToken(time.Time{}))
	daemon, cli := provider.NewRegistry(), provider.NewRegistry()
	t.Cleanup(daemon.Close)
	t.Cleanup(cli.Close)
	renewed := make(chan error, 2)
	for _, registry := range []*provider.Registry{daemon, cli} {
		p, err := registry.GetOrCreate(params)
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			_, err := p.RefreshAuthorization(context.Background(), "Bearer stored-access")
			renewed <- err
		}()
	}

	testutil.WaitForReceive(t, endpoint.arrived, "the first renewal to reach the token endpoint")
	testutil.WaitForReceive(t, endpoint.arrived, "the second renewal to reach the token endpoint")
	endpoint.release[0]()
	first := testutil.WaitForReceive(t, renewed, "the first renewal to end")
	endpoint.release[1]()
	second := testutil.WaitForReceive(t, renewed, "the second renewal to end")

	if first != nil || second != nil {
		t.Fatalf("renewals = %v, %v; want both to end with the rotated login", first, second)
	}
	if daemon.LoginRevoked("srv") || cli.LoginRevoked("srv") {
		t.Error("a process whose old refresh token was refused marked the login revoked, though the other renewed it")
	}
}

// rotatingTokenEndpoint refuses the refresh token it replaced.
type rotatingTokenEndpoint struct {
	url     string
	arrived chan struct{}
	release [2]func()
}

func newRotatingTokenEndpoint(t *testing.T) *rotatingTokenEndpoint {
	t.Helper()
	gates := [2]chan struct{}{make(chan struct{}), make(chan struct{})}
	e := &rotatingTokenEndpoint{
		arrived: make(chan struct{}, len(gates)),
		release: [2]func(){sync.OnceFunc(func() { close(gates[0]) }), sync.OnceFunc(func() { close(gates[1]) })},
	}
	var mu sync.Mutex
	var requests int
	current := "stored-refresh"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		turn := requests
		requests++
		mu.Unlock()
		if turn < len(gates) {
			e.arrived <- struct{}{}
			<-gates[turn]
		}
		mu.Lock()
		defer mu.Unlock()
		if r.FormValue("refresh_token") != current {
			testutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_grant"})
			return
		}
		current = fmt.Sprintf("refresh-%d", turn)
		testutil.WriteJSON(w, http.StatusOK, map[string]any{
			"access_token": fmt.Sprintf(
				"access-%d",
				turn,
			),
			"refresh_token": current,
			"token_type":    "Bearer",
			"expires_in":    3600,
		})
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { e.release[0](); e.release[1]() })
	e.url = srv.URL + "/token"
	return e
}
