//go:build test

package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/configui"
	"github.com/getfusi/mini/internal/mcptest"
	"github.com/getfusi/mini/internal/testutil"
	"github.com/getfusi/mini/internal/transport"
)

func previewServer(t *testing.T, conn transport.Connection) *Server {
	t.Helper()
	srv := newInternalTestServer(t)
	sc := config.ServerConfig{Name: "svc", Permissions: &config.PermissionsConfig{Hidden: []string{"drop"}}}
	srv.recordConfigServers([]config.ServerConfig{sc})
	if err := srv.AddConnection(t.Context(), sc, conn); err != nil {
		t.Fatal(err)
	}
	return srv
}

func TestConfigPageCall_sendsTheArgumentsAnAgentCallWould(t *testing.T) {
	for _, tc := range []struct {
		name, args, want string
	}{
		{name: "to a hidden tool", args: `{"id":"a-1","force":true}`, want: `{"force":true,"id":"a-1"}`},
		{name: "with an integer past float precision", args: `{"id":12345678901234567890}`, want: `{"id":12345678901234567890}`},
		{name: "with none given", args: ``, want: `{}`},
		{name: "without mini's own controls", args: `{"id":1,"__mini":{"projection":"raw"}}`, want: `{"id":1}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conn := &transport.FakeConnection{
				Tools: []transport.ToolDefinition{{Name: "getData"}, {Name: "drop"}},
				Responses: map[string]json.RawMessage{
					"tools/call": json.RawMessage(`{"content":[{"type":"text","text":"ok"}]}`),
				},
			}
			srv := previewServer(t, conn)

			_, err := configPageBackend{srv}.Call(t.Context(), configui.CallRequest{
				Server: "svc", Tool: "drop", Arguments: json.RawMessage(tc.args),
			})

			var sent struct {
				Name      string          `json:"name"`
				Arguments json.RawMessage `json:"arguments"`
			}
			if decodeErr := json.Unmarshal(conn.LastParams, &sent); decodeErr != nil {
				t.Fatal(decodeErr)
			}
			if err != nil || sent.Name != "drop" || string(sent.Arguments) != tc.want {
				t.Errorf("Call = %v; upstream got %s, want drop with %s", err, conn.LastParams, tc.want)
			}
		})
	}
}

func TestConfigPageCall_aCutResultShowsTheNoticeButWritesNoFile(t *testing.T) {
	conn := &transport.FakeConnection{
		Tools: []transport.ToolDefinition{{Name: "getData"}},
		Responses: map[string]json.RawMessage{
			"tools/call": json.RawMessage(
				`{"content":[{"type":"text","text":"{\"secret\":\"` + strings.Repeat("x", 400) + `\",\"id\":1}"}]}`,
			),
		},
	}
	srv := previewServer(t, conn)
	srv.projections["svc"] = map[string]*config.ProjectionConfig{"getData": {Exclude: []string{"secret"}}}

	result, err := configPageBackend{srv}.Call(t.Context(), configui.CallRequest{Server: "svc", Tool: "getData"})

	if err != nil || !strings.Contains(string(result.Agent), `\"file\":\"preview\"`) ||
		result.AgentTokens >= result.RawTokens {
		t.Errorf("Call = %v; agent view %.200s, want it trimmed with the notice naming preview", err, result.Agent)
	}
	files, err := os.ReadDir(srv.store.Dir())
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 0 {
		t.Errorf("the preview wrote %d recovery files, want none", len(files))
	}
}

func TestConfigPageCall_showsAListResultAsAnAgentReceivesIt(t *testing.T) {
	conn := &transport.FakeConnection{
		Tools: []transport.ToolDefinition{{Name: "getData"}},
		Responses: map[string]json.RawMessage{
			"tools/call": json.RawMessage(`{"content":[],"structuredContent":[{"id":1}]}`),
		},
	}

	result, err := configPageBackend{
		previewServer(t, conn),
	}.Call(
		t.Context(),
		configui.CallRequest{Server: "svc", Tool: "getData"},
	)

	want := `{"content":[{"type":"text","text":"[{\"id\":1}]"}]}`
	if err != nil || string(result.Agent) != want {
		t.Errorf("Call = %s, %v; want the list as the text block an agent gets: %s", result.Agent, err, want)
	}
}

func TestConfigPageCall_refusesWhatTheServerDoesntOffer(t *testing.T) {
	srv := previewServer(t, &transport.FakeConnection{Tools: []transport.ToolDefinition{{Name: "getData"}}})
	for _, tc := range []struct {
		req  configui.CallRequest
		want error
	}{
		{req: configui.CallRequest{Server: "svc", Tool: "nope"}, want: configui.ErrUnknownTool},
		{req: configui.CallRequest{Server: "gone", Tool: "getData"}, want: configui.ErrUnknownServer},
		{req: configui.CallRequest{Server: "svc", Tool: "getData", Arguments: json.RawMessage(`[1]`)}, want: configui.ErrBadArguments},
	} {
		if _, err := (configPageBackend{srv}).Call(t.Context(), tc.req); !errors.Is(err, tc.want) {
			t.Errorf("Call(%s.%s) = %v, want %v", tc.req.Server, tc.req.Tool, err, tc.want)
		}
	}
}

func TestConfigPageCall_aToolErrorIsShownAsReturned(t *testing.T) {
	failed := json.RawMessage(`{"content":[{"type":"text","text":"no such row"}],"isError":true}`)
	conn := &transport.FakeConnection{
		Tools: []transport.ToolDefinition{
			{Name: "getData"},
		},
		Responses: map[string]json.RawMessage{"tools/call": failed},
	}

	result, err := configPageBackend{
		previewServer(t, conn),
	}.Call(
		t.Context(),
		configui.CallRequest{Server: "svc", Tool: "getData"},
	)

	if err != nil || string(result.Raw) != string(failed) || string(result.Agent) != string(failed) {
		t.Errorf("Call = %+v, %v; want the error result as both views", result, err)
	}
}

func TestConfigPageCall_endsTheUpstreamCallWhenTheRequestEnds(t *testing.T) {
	conn := &callUntilCancelled{
		FakeConnection: &transport.FakeConnection{Tools: []transport.ToolDefinition{{Name: "getData"}}},
		entered:        make(chan struct{}),
	}
	srv := previewServer(t, conn)
	ctx, cancel := context.WithCancel(t.Context())
	called := testutil.RunInBackground(func() error {
		_, err := configPageBackend{srv}.Call(ctx, configui.CallRequest{Server: "svc", Tool: "getData"})
		return err
	})
	testutil.WaitForReceive(t, conn.entered, "the call to reach the upstream")

	cancel()

	if err := testutil.WaitForReceive(t, called, "the call to end"); !errors.Is(err, context.Canceled) {
		t.Errorf("Call = %v, want it cancelled with the request", err)
	}
}

func TestConfigPageCall_aPerSessionServerClosesThePreviewsConnection(t *testing.T) {
	pong := func(mcptest.Request) mcptest.Reply {
		return mcptest.Reply{Result: map[string]any{"content": []any{map[string]any{"type": "text", "text": "pong"}}}}
	}
	refuse := func(mcptest.Request) mcptest.Reply {
		return mcptest.Reply{Error: &mcptest.Error{Code: -32000, Message: "boom"}}
	}
	for _, tc := range []struct {
		name   string
		call   mcptest.Method
		wantOK bool
	}{
		{name: "after a result", call: pong, wantOK: true},
		{name: "after an upstream error", call: refuse},
	} {
		t.Run(tc.name, func(t *testing.T) {
			streams := &listenStreams{testEnded: make(chan struct{}), previewOpened: make(chan struct{})}
			up := mcptest.NewHTTP(t, mcptest.Upstream{
				Tools: []mcptest.Tool{{Name: "ping"}},
				Methods: map[string]mcptest.Method{
					"initialize": announcesToolChanges, "tools/call": streams.afterThePreviewListens(tc.call),
				},
				Intercept: streams.hold,
			})
			t.Cleanup(func() { close(streams.testEnded) })
			srv := newInternalTestServer(t)
			srv.cfg.DangerousAllowPrivateURLs = true
			sc := config.ServerConfig{
				Name:        "svc",
				Transport:   "http",
				URL:         up.URL,
				SessionMode: config.SessionModePerSession,
			}
			if err := srv.AddUpstream(t.Context(), sc); err != nil {
				t.Fatal(err)
			}
			waitUntil(t, "the server's own stream to open", func() bool { return streams.opened.Load() == 1 })

			_, err := configPageBackend{srv}.Call(t.Context(), configui.CallRequest{Server: "svc", Tool: "ping"})

			if (err == nil) != tc.wantOK {
				t.Fatalf("Call = %v, want ok %v", err, tc.wantOK)
			}
			if streams.opened.Load() != 2 {
				t.Fatalf(
					"the preview opened %d streams in all, want its own beside the server's",
					streams.opened.Load(),
				)
			}
			waitUntil(t, "the preview's stream to close", func() bool { return streams.open.Load() == 1 })
		})
	}
}

func announcesToolChanges(mcptest.Request) mcptest.Reply {
	return mcptest.Reply{Result: map[string]any{
		"protocolVersion": mcptest.LatestLegacyVersion,
		"capabilities":    map[string]any{"tools": map[string]any{"listChanged": true}},
		"serverInfo":      map[string]any{"name": "mcptest", "version": "0"},
	}}
}

type listenStreams struct {
	opened, open  atomic.Int32
	testEnded     chan struct{}
	previewOpened chan struct{}
}

// The preview's connection opens its stream from a goroutine after initialize, so without this wait
// the call can return, and the preview close, before that stream reaches the upstream.
func (l *listenStreams) afterThePreviewListens(call mcptest.Method) mcptest.Method {
	return func(req mcptest.Request) mcptest.Reply {
		select {
		case <-l.previewOpened:
			return call(req)
		case <-time.After(5 * time.Second):
			return mcptest.Reply{Error: &mcptest.Error{Code: -32000, Message: "the preview never opened its stream"}}
		}
	}
}

func (l *listenStreams) hold(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodGet {
		return false
	}
	if l.opened.Add(1) == 2 {
		close(l.previewOpened)
	}
	l.open.Add(1)
	defer l.open.Add(-1)
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	http.NewResponseController(w).
		Flush()
		//nolint:errcheck // a stream that fails to start ends the request, which the test then sees
	select {
	case <-r.Context().Done():
	case <-l.testEnded:
	}
	return true
}

func TestConfigPageCall_addsItsTimeToTheServersAverage(t *testing.T) {
	fake := clock.NewFake()
	conn := &callAdvancing{
		FakeConnection: &transport.FakeConnection{
			Tools:     []transport.ToolDefinition{{Name: "getData"}},
			Responses: map[string]json.RawMessage{"tools/call": json.RawMessage(`{"content":[]}`)},
		},
		clock: fake, by: 40 * time.Millisecond,
	}
	srv := newInternalTestServer(t)
	srv.clock = fake
	sc := config.ServerConfig{Name: "svc"}
	srv.recordConfigServers([]config.ServerConfig{sc})
	if err := srv.AddConnection(t.Context(), sc, conn); err != nil {
		t.Fatal(err)
	}

	if _, err := (configPageBackend{srv}).Call(
		t.Context(),
		configui.CallRequest{Server: "svc", Tool: "getData"},
	); err != nil {
		t.Fatal(err)
	}

	stats := map[string]any{}
	srv.upstreams.get("svc").appendPerfStats(stats)
	if stats["avg_latency_ms"] != int64(40) {
		t.Errorf("stats = %v, want the page call's 40ms as the average", stats)
	}
}

type callAdvancing struct {
	*transport.FakeConnection
	clock *clock.Fake
	by    time.Duration
}

func (c *callAdvancing) Call(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
	if method == "tools/call" {
		c.clock.Advance(c.by)
	}
	return c.FakeConnection.Call(ctx, method, params)
}

type callUntilCancelled struct {
	*transport.FakeConnection
	entered chan struct{}
}

func (c *callUntilCancelled) Call(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
	if method != "tools/call" {
		return c.FakeConnection.Call(ctx, method, params)
	}
	close(c.entered)
	<-ctx.Done()
	return nil, ctx.Err()
}
