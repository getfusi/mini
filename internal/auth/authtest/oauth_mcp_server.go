package authtest

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/getfusi/mini/internal/mcptest"
	"github.com/getfusi/mini/internal/testutil"
)

type OAuthMCPServerParams struct {
	AuthServerURL   string
	BlockConnecting bool
	FailConnecting  bool
	// RevokedAccessToken is turned away like a request without a token.
	RevokedAccessToken string
}

// OAuthMCPServer is an MCP server that needs a token from AuthServerURL: a request without one
// gets a 401 challenge naming its resource metadata, and a request with one reaches a getData tool.
type OAuthMCPServer struct {
	URL string
	// Connecting receives when a request with a token arrives.
	Connecting        <-chan struct{}
	UnblockConnecting func()
	revoked           atomic.Bool
}

// Revoke turns every token away from now on, as a provider does once it forgets a login.
func (m *OAuthMCPServer) Revoke() { m.revoked.Store(true) }

func NewOAuthMCPServer(t testing.TB, p OAuthMCPServerParams) *OAuthMCPServer {
	t.Helper()
	connecting, unblocked := make(chan struct{}, 1), make(chan struct{})
	m := &OAuthMCPServer{Connecting: connecting, UnblockConnecting: sync.OnceFunc(func() { close(unblocked) })}
	if !p.BlockConnecting {
		m.UnblockConnecting()
	}
	srv := httptest.NewServer(oauthMCPHandler(oauthMCPHandlerParams{
		OAuthMCPServerParams: p, revoked: &m.revoked, connecting: connecting, unblocked: unblocked,
	}))
	t.Cleanup(func() { m.UnblockConnecting(); srv.Close() })
	m.URL = srv.URL
	return m
}

type oauthMCPHandlerParams struct {
	OAuthMCPServerParams
	revoked    *atomic.Bool
	connecting chan<- struct{}
	unblocked  <-chan struct{}
}

func oauthMCPHandler(p oauthMCPHandlerParams) http.Handler {
	mcp := getDataHandler()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/.well-known/oauth-protected-resource") {
			testutil.WriteJSON(w, http.StatusOK, ProtectedResource{
				Resource: "http://" + r.Host, AuthorizationServers: []string{p.AuthServerURL},
			})
			return
		}
		if !p.accepts(r.Header.Get("Authorization")) {
			Challenge{ResourceMetadata: "http://" + r.Host + "/.well-known/oauth-protected-resource"}.Write(w)
			return
		}
		select {
		case p.connecting <- struct{}{}:
		default:
		}
		<-p.unblocked
		if p.FailConnecting {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		mcp.ServeHTTP(w, r)
	})
}

func (p oauthMCPHandlerParams) accepts(authorization string) bool {
	revoked := p.RevokedAccessToken != "" && authorization == "Bearer "+p.RevokedAccessToken
	return authorization != "" && !revoked && !p.revoked.Load()
}

func getDataHandler() *mcptest.Handler {
	return mcptest.NewHandler(mcptest.Upstream{
		Tools: []mcptest.Tool{{Name: "getData"}},
		Methods: map[string]mcptest.Method{"tools/call": func(mcptest.Request) mcptest.Reply {
			return mcptest.Reply{
				Result: map[string]any{"content": []any{map[string]any{"type": "text", "text": `{"data":"ok"}`}}},
			}
		}},
	})
}
