//go:build test

package provider_test

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/getfusi/mini/internal/auth/provider"
	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/testutil"
	"github.com/getfusi/mini/internal/transport"
)

type refreshResult struct {
	header string
	err    error
}

func refreshStoredLogin(ctx context.Context, p transport.AuthorizationProvider) <-chan refreshResult {
	done := make(chan refreshResult, 1)
	go func() {
		header, err := p.RefreshAuthorization(ctx, "Bearer stored-access")
		done <- refreshResult{header, err}
	}()
	return done
}

type competingRefreshes struct {
	first, second <-chan refreshResult
	release       func()
	waiter        *provider.Registry
}

func startCompetingRefreshes(t *testing.T, f *providerFixture) competingRefreshes {
	t.Helper()
	reg := provider.NewRegistry()
	t.Cleanup(reg.Close)
	cli, err := reg.GetOrCreate(f.params)
	if err != nil {
		t.Fatal(err)
	}
	received, release := f.endpoint.HoldNextRequest()
	t.Cleanup(release)
	first := refreshStoredLogin(t.Context(), f.provider)
	testutil.WaitForReceive(t, received, "daemon refresh")
	second := refreshStoredLogin(t.Context(), cli)
	waitForRefreshLock(t, f)
	return competingRefreshes{first: first, second: second, release: release, waiter: reg}
}

func TestRefreshAuthorization_independentRegistriesRotateOnce(t *testing.T) {
	f := newProviderFixture(t, providerSetup{Token: storedToken(time.Time{})})
	calls := startCompetingRefreshes(t, f)
	calls.release()
	checkRenewed(t, calls.first)
	f.clock.Advance(time.Second)
	checkRenewed(t, calls.second)
	if hits := f.endpoint.Hits.Load(); hits != 1 {
		t.Errorf("token endpoint received %d requests, want one rotation across both registries", hits)
	}
}

func TestRefreshAuthorization_waiterAdoptsRenewalThatKeptTheAccessToken(t *testing.T) {
	f := newProviderFixture(t, providerSetup{Token: storedToken(time.Time{})})
	f.endpoint.AccessToken = "stored-access"
	calls := startCompetingRefreshes(t, f)
	calls.release()
	first := testutil.WaitForReceive(t, calls.first, "first renewal")
	if first.err != nil {
		t.Fatal(first.err)
	}
	f.clock.Advance(time.Second)
	second := testutil.WaitForReceive(t, calls.second, "waiting caller to take up the saved renewal")
	if second.err != nil || second.header != "Bearer stored-access" {
		t.Errorf("waiting refresh = %+v, want the saved renewal", second)
	}
	if hits := f.endpoint.Hits.Load(); hits != 1 {
		t.Errorf("token endpoint received %d requests, want one", hits)
	}
}

func TestAuthorization_duringBackoff_servesValidTokenWhileAnotherProcessRefreshes(t *testing.T) {
	f := newProviderFixture(t, providerSetup{Token: storedToken(clock.NewFake().Now().Add(time.Minute))})
	f.endpoint.Status.Store(http.StatusServiceUnavailable)
	if _, err := f.provider.Authorization(t.Context()); err != nil {
		t.Fatalf("first call (sets backoff): %v", err)
	}
	f.endpoint.Status.Store(http.StatusOK)
	cli, err := newProvider(t, f.params)
	if err != nil {
		t.Fatal(err)
	}
	received, release := f.endpoint.HoldNextRequest()
	t.Cleanup(release)
	refreshing := refreshStoredLogin(t.Context(), cli)
	testutil.WaitForReceive(t, received, "the other process's refresh")

	served := make(chan refreshResult, 1)
	go func() {
		header, err := f.provider.Authorization(t.Context())
		served <- refreshResult{header, err}
	}()
	got := testutil.WaitForReceive(t, served, "a valid token without waiting for the other refresh")
	if got.err != nil || got.header != "Bearer stored-access" {
		t.Errorf("Authorization during backoff = %+v, want the still valid token", got)
	}
	release()
	checkRenewed(t, refreshing)
}

func waitForRefreshLock(t *testing.T, f *providerFixture) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if err := f.clock.BlockUntilContext(ctx, 1); err != nil {
		t.Fatalf("second caller didn't wait, got %d token requests", f.endpoint.Hits.Load())
	}
}

func checkRenewed(t *testing.T, done <-chan refreshResult) {
	t.Helper()
	res := testutil.WaitForReceive(t, done, "renewal")
	if res.err != nil || res.header != "Bearer new-access" {
		t.Fatalf("refresh = %+v, want the rotated access token", res)
	}
}

func TestRefreshAuthorization_registryClosedWhileWaiting(t *testing.T) {
	f := newProviderFixture(t, providerSetup{Token: storedToken(time.Time{})})
	calls := startCompetingRefreshes(t, f)
	calls.waiter.Close()
	res := testutil.WaitForReceive(t, calls.second, "registry shutdown to interrupt lock wait")
	if !errors.Is(res.err, context.Canceled) || f.endpoint.Hits.Load() != 1 {
		t.Errorf("waiting refresh = %+v, requests = %d, want cancellation and one request", res, f.endpoint.Hits.Load())
	}
	calls.release()
	checkRenewed(t, calls.first)
}

func TestRefreshAuthorization_cannotCreateLock_leavesTokenUnused(t *testing.T) {
	f := newProviderFixture(t, providerSetup{Token: storedToken(time.Time{})})
	makeInternalReadOnly(t, f.dir)

	_, err := f.provider.RefreshAuthorization(t.Context(), "Bearer stored-access")
	if !errors.Is(err, provider.ErrTransientRefresh) || !errors.Is(err, os.ErrPermission) {
		t.Fatalf("refresh error = %v, want transient permission error", err)
	}
	if hits := f.endpoint.Hits.Load(); hits != 0 {
		t.Errorf("token endpoint received %d requests without a lock", hits)
	}
}

func makeInternalReadOnly(t *testing.T, dir string) {
	t.Helper()
	internal := filepath.Join(dir, "internal")
	if err := os.Chmod(internal, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(internal, 0o700) }) //nolint:errcheck
}

func TestRefreshAuthorization_lockWaitUsesRefreshBudget(t *testing.T) {
	f := newProviderFixture(t, providerSetup{Token: storedToken(time.Time{})})
	received, release := f.endpoint.HoldNextRequest()
	t.Cleanup(release)
	first := refreshStoredLogin(t.Context(), f.provider)
	testutil.WaitForReceive(t, received, "daemon refresh")

	synctest.Test(t, func(t *testing.T) {
		params := f.params
		params.Clock = nil
		cli, err := newProvider(t, params)
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		_, err = cli.RefreshAuthorization(t.Context(), "Bearer stored-access")
		if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 10*time.Second {
			t.Fatalf("waiting for lock took %v, error = %v, want timeout within 10s", time.Since(start), err)
		}
	})
	release()
	checkRenewed(t, first)
}

func TestRefreshAuthorization_waiterDoesNotReuseAnUnsavedRotation(t *testing.T) {
	f := newProviderFixture(t, providerSetup{Token: storedToken(time.Time{})})
	calls := startCompetingRefreshes(t, f)
	makeInternalReadOnly(t, f.dir)
	calls.release()
	checkRenewed(t, calls.first)
	f.clock.Advance(time.Second)
	res := testutil.WaitForReceive(t, calls.second, "waiting caller to see the unchanged login")
	if !errors.Is(res.err, provider.ErrTransientRefresh) || f.endpoint.Hits.Load() != 1 {
		t.Errorf(
			"waiting refresh = %+v, requests = %d, want a transient error and one request",
			res,
			f.endpoint.Hits.Load(),
		)
	}
}
