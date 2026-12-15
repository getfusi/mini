//go:build test

package server

import (
	"errors"
	"testing"

	"golang.org/x/oauth2"

	"github.com/getfusi/mini/internal/auth"
	"github.com/getfusi/mini/internal/auth/authtest"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/config/configtest"
	"github.com/getfusi/mini/internal/testutil"
)

func TestCommitAndReplace_savesTheTokenOnlyForALoginNotCancelled(t *testing.T) {
	sc := config.ServerConfig{
		Name: "svc", Transport: "http", URL: "http://127.0.0.1:1/mcp",
		Auth: &config.AuthConfig{Type: config.AuthTypeOAuth2, ClientID: "c", TokenURL: "http://127.0.0.1:1/token"},
	}
	startLogin := func(t *testing.T, srv *Server) *authFlowState {
		t.Helper()
		flow := storeLogin(srv, authtest.StartLogin(t, &config.AuthConfig{}), "svc")
		return flow
	}

	t.Run("a login whose server is still there saves its token", func(t *testing.T) {
		srv := newInternalTestServer(t)
		flow := startLogin(t, srv)

		if _, err := srv.commitAndReplace(sc, flow, loginWith(t, sc, "fresh")); err != nil {
			t.Fatal(err)
		}

		if saved, err := auth.LoadLogin(srv.configDir, "svc"); err != nil || saved.Token.AccessToken != "fresh" {
			t.Errorf("saved login = %v, %v; want token fresh", saved, err)
		}
	})
	t.Run("a login that finishes after its server was removed saves nothing", func(t *testing.T) {
		srv := newInternalTestServer(t)
		startedBeforeTheRemove := startLogin(t, srv)
		unlock := srv.serverLocks.lock("svc")
		srv.remove("svc", retireRemoved)
		unlock()

		_, err := srv.commitAndReplace(sc, startedBeforeTheRemove, loginWith(t, sc, "late"))

		if !errors.Is(err, errLoginCancelled) {
			t.Errorf("commit = %v, want errLoginCancelled", err)
		}
		if _, err := auth.LoadLogin(srv.configDir, "svc"); !auth.IsNotFound(err) {
			t.Errorf("token after a refused commit: %v, want none", err)
		}
	})
	t.Run("a login waiting on the name's lock while a remove holds it saves nothing", func(t *testing.T) {
		srv := newInternalTestServer(t)
		flow := startLogin(t, srv)
		unlock := srv.serverLocks.lock("svc")
		committed := testutil.RunInBackground(func() error {
			_, err := srv.commitAndReplace(sc, flow, loginWith(t, sc, "late"))
			return err
		})
		waitUntil(t, "the login to wait on svc's lock", func() bool { return srv.NameLockCallers("svc") >= 2 })

		srv.remove("svc", retireRemoved)
		unlock()

		if err := testutil.WaitForReceive(t, committed, "the login's commit"); !errors.Is(err, errLoginCancelled) {
			t.Errorf("commit = %v, want errLoginCancelled", err)
		}
		if _, err := auth.LoadLogin(srv.configDir, "svc"); !auth.IsNotFound(err) {
			t.Errorf("token after a remove the login waited behind: %v, want none", err)
		}
	})
}

func loginWith(t *testing.T, sc config.ServerConfig, accessToken string) *auth.Login {
	t.Helper()
	return authtest.LoginFor(t, sc, &oauth2.Token{AccessToken: accessToken})
}

func TestAwaitAuthAndReplace_tellsAgentsWhenTheReplaceRemovesListedTools(t *testing.T) {
	f := newLoginFixture(t, authtest.OAuthMCPServerParams{FailConnecting: true})
	startListing(f.srv, f.sc, "ping")
	stream := readyAgentStream(f.srv)
	login := f.postLogin(t.Context(), t, "svc")

	authtest.CompleteAuthorization(t, login.authURL(t), "test-auth-code")
	login.next(t)

	if got := receiveCount(stream); got != 1 {
		t.Errorf("a login that replaced svc, whose new connect failed, sent %d tools/list_changed, want 1", got)
	}
}

func TestReplaceAfterLogin_appliesAnAliasEditedInTheFile(t *testing.T) {
	srv := newInternalTestServer(t)
	installAliasedPing(t, srv, "old")
	configtest.WriteServer(t, srv.configDir, svcWithPingAlias("run", "new"))
	unlock := srv.serverLocks.lock("svc")

	srv.replaceAfterLogin("svc")
	unlock()

	if rule := srv.projections.exactRule("svc", "ping"); rule == nil || rule.Alias != "new" {
		t.Errorf("live ping rule after the login's replace = %+v, want the file's alias new", rule)
	}
}
