//go:build test

package server_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/server"
	"github.com/getfusi/mini/internal/testutil"
	"github.com/getfusi/mini/internal/transport"
)

func TestToolsChangedRefreshesOnlyNotifyingUpstream(t *testing.T) {
	srv := newTestServer(t, server.Params{})
	defer srv.Close()
	one, two := fakeConn("old"), fakeConn("still")
	addProxyConn(addProxyConnParams{T: t, Server: srv, Name: "one", Connection: one})
	addProxyConn(addProxyConnParams{T: t, Server: srv, Name: "two", Connection: two})

	one.SetTools(fakeConn("new").Tools)
	two.SetTools(fakeConn("wrong").Tools)
	emitToolsChanged(one)

	eventually(t, func() bool {
		tools := toolsList(t, srv)
		return containsName(tools, "one__new") &&
			!containsName(tools, "one__old") &&
			containsName(tools, "two__still") &&
			!containsName(tools, "two__wrong")
	})
}

func TestToolsChangedRefresh_aChangedListTellsAgentsWithoutWaitingForATick(t *testing.T) {
	srv := newTestServer(t, server.Params{})
	conn := fakeConn("old")
	addProxyConn(addProxyConnParams{T: t, Server: srv, Name: "svc", Connection: conn})
	agent := openAgent(t, srv)

	conn.SetTools(fakeConn("new").Tools)
	emitToolsChanged(conn)

	agent.waitForLine("notifications/tools/list_changed")
}

func TestToolsChangedRefreshFailureKeepsOldCatalog(t *testing.T) {
	srv := newTestServer(t, server.Params{})
	defer srv.Close()
	conn := fakeConn("old")
	addProxyConn(addProxyConnParams{T: t, Server: srv, Name: "svc", Connection: conn})
	initialCalls := conn.ListToolsCallCount()

	conn.SetTools(fakeConn("new").Tools)
	conn.SetError(errors.New("list failed"))
	emitToolsChanged(conn)

	eventually(t, func() bool { return conn.ListToolsCallCount() > initialCalls })
	tools := toolsList(t, srv)
	if !containsName(tools, "svc__old") || containsName(tools, "svc__new") {
		t.Fatalf("failed refresh changed catalog: %v", toolNames(tools))
	}
}

func TestRemoveServerWhoseCloseDeliversToolsChanged(t *testing.T) {
	srv := newTestServer(t, server.Params{})
	defer srv.Close()
	writeTestServerConfig(t, srv, config.ServerConfig{Name: "svc"})
	conn := notifyOnCloseConn{fakeConn("tool")}
	if err := srv.AddConnection(context.Background(), config.ServerConfig{Name: "svc"}, conn); err != nil {
		t.Fatalf("AddConnection: %v", err)
	}

	removed := make(chan struct{})
	go func() {
		serve(t, srv, callTool("config", map[string]any{"action": "remove_server", "server": "svc"}))
		close(removed)
	}()

	testutil.WaitForReceive(t, removed, "remove_server to close a connection that sent tools/list_changed during Close")
	if srv.ToolCount("svc") != 0 {
		t.Error("svc still registered after remove_server")
	}
}

func TestToolsChangedRefreshFinishingAfterItsServerWasRemovedOrReplaced_publishesNothing(t *testing.T) {
	for _, tc := range svcLifecycleChanges {
		t.Run(tc.name, func(t *testing.T) {
			srv, finishRefresh := refreshHeldInListTools(t)

			tc.change(t, srv)
			finishRefresh()
			srv.Close() // waits for the refresh to finish

			assertSvcServes(t, srv, tc.servesAfter...)
		})
	}
}

func refreshHeldInListTools(t *testing.T) (srv *server.Server, finishRefresh func()) {
	t.Helper()
	srv, refresh := newTestServer(t, server.Params{}), newHeldStep(t)
	conn := &heldRefreshConn{FakeConnection: fakeConn("tool"), refresh: refresh}
	if err := srv.AddConnection(context.Background(), config.ServerConfig{Name: "svc"}, conn); err != nil {
		t.Fatal(err)
	}
	conn.SetTools(fakeConn("late").Tools)
	emitToolsChanged(conn.FakeConnection)
	refresh.awaitReached("the refresh to list tools")
	return srv, refresh.release
}

type heldRefreshConn struct {
	*transport.FakeConnection
	refresh *heldStep
}

func (c *heldRefreshConn) ListTools(ctx context.Context) (transport.ToolList, error) {
	if c.ListToolsCallCount() > 0 {
		c.refresh.arrive()
		select { // a stop cancels the refresh and waits for it, as a real connection's ListTools allows
		case <-c.refresh.gate:
		case <-ctx.Done():
		}
	}
	return c.FakeConnection.ListTools(ctx)
}

type notifyOnCloseConn struct{ *transport.FakeConnection }

func (c notifyOnCloseConn) Close() error {
	emitToolsChanged(c.FakeConnection)
	return c.FakeConnection.Close()
}

func emitToolsChanged(conn *transport.FakeConnection) {
	conn.EmitNotification(transport.Notification{
		JsonRPC: transport.JsonRPCVersion,
		Method:  transport.NotificationToolsChanged,
	})
}

func eventually(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("condition was not met before timeout")
}

func TestToolsChangedRefresh_aConnectionError_reconnects(t *testing.T) {
	srv := newTestServer(t, server.Params{})
	conn := newRefreshFailingConn(&transport.ConnectionError{Err: errors.New("connection reset")})
	if err := srv.AddConnection(context.Background(), config.ServerConfig{Name: "svc"}, conn); err != nil {
		t.Fatal(err)
	}

	emitToolsChanged(conn.FakeConnection)

	eventually(t, func() bool { return srv.IsOpening("svc") })
}

func TestToolsChangedRefresh_hittingItsOwnDeadline_doesNotReconnect(t *testing.T) {
	srv := newTestServer(t, server.Params{})
	conn := newRefreshFailingConn(context.DeadlineExceeded)
	if err := srv.AddConnection(context.Background(), config.ServerConfig{Name: "svc"}, conn); err != nil {
		t.Fatal(err)
	}

	emitToolsChanged(conn.FakeConnection)
	testutil.WaitForReceive(t, conn.refreshes, "the refresh to ask for tools")
	emitToolsChanged(conn.FakeConnection)
	testutil.WaitForReceive(t, conn.refreshes, "a second refresh, which starts only after the first has finished")

	if srv.IsOpening("svc") {
		t.Fatal("a refresh that timed out reconnected the upstream")
	}
}

type refreshFailingConn struct {
	*transport.FakeConnection
	err       error
	refreshes chan struct{}
}

func newRefreshFailingConn(err error) *refreshFailingConn {
	return &refreshFailingConn{FakeConnection: fakeConn("tool"), err: err, refreshes: make(chan struct{}, 2)}
}

func (c *refreshFailingConn) ListTools(ctx context.Context) (transport.ToolList, error) {
	if c.ListToolsCallCount() == 0 {
		return c.FakeConnection.ListTools(ctx)
	}
	select {
	case c.refreshes <- struct{}{}:
	default:
	}
	return transport.ToolList{}, c.err
}
