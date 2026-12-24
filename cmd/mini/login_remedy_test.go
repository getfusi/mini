//go:build test

package main

import (
	"context"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/testutil"
)

func TestLoginRemedy_aRefreshCutShortByTheCommandsDeadlineSaysItRanOutOfTime(t *testing.T) {
	s := writeOAuthServerWithLogin(
		t,
		&oauth2.Token{AccessToken: "stored-access", RefreshToken: "r1", Expiry: time.Now().Add(-time.Hour)},
	)
	refreshing, release := s.token.HoldNextRequest()
	t.Cleanup(release)
	ctx, endCommand := context.WithCancelCause(context.Background())
	probe := probeWith(config.DefaultConfig(), s.configDir, newProviderRegistry(ctx))
	probed := make(chan error, 1)
	go func() {
		_, err := probe(ctx, s.server)
		probed <- err
	}()

	testutil.WaitForReceive(t, refreshing, "the token refresh to start")
	endCommand(context.DeadlineExceeded)
	err := testutil.WaitForReceive(t, probed, "the probe to end")

	if want := "couldn't renew the login for live in time, try again"; err == nil || err.Error() != want {
		t.Errorf("probe error = %v, want %q", err, want)
	}
}
