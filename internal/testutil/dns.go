package testutil

import (
	"context"
	"net"
	"net/http"
	"slices"
	"sync"
	"testing"

	"golang.org/x/net/dns/dnsmessage"
)

// LocalDNS answers every lookup this process makes with 127.0.0.1, so a test can use any host name without
// reaching a real one.
type LocalDNS struct {
	mu    sync.Mutex
	asked []string
}

// UseLocalDNS replaces the process's resolver until the test ends, so the test can't run in parallel with others.
func UseLocalDNS(t testing.TB) *LocalDNS {
	t.Helper()
	conn, err := (&net.ListenConfig{}).ListenPacket(t.Context(), "udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	httpTransport, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		t.Fatal("http.DefaultTransport was replaced")
	}
	dns, resolver := &LocalDNS{}, net.DefaultResolver
	go dns.serve(conn)
	preferGo, dial, proxy := resolver.PreferGo, resolver.Dial, httpTransport.Proxy
	t.Cleanup(func() {
		resolver.PreferGo, resolver.Dial, httpTransport.Proxy = preferGo, dial, proxy
		httpTransport.CloseIdleConnections()
		conn.Close()
	})
	resolver.PreferGo, httpTransport.Proxy = true, nil // A proxy would look the name up itself.
	resolver.Dial = func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "udp", conn.LocalAddr().String())
	}
	return dns
}

// Asked returns the names looked up so far, each once, in ASCII order.
func (d *LocalDNS) Asked() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Compact(slices.Sorted(slices.Values(d.asked)))
}

func (d *LocalDNS) serve(conn net.PacketConn) {
	packet := make([]byte, 1500)
	for {
		n, client, err := conn.ReadFrom(packet)
		if err != nil {
			return
		}
		var query dnsmessage.Message
		if query.Unpack(packet[:n]) != nil || len(query.Questions) != 1 {
			continue
		}
		if reply, err := d.answer(query); err == nil {
			conn.WriteTo(reply, client) //nolint:errcheck // a lost reply fails the lookup, which the test sees
		}
	}
}

func (d *LocalDNS) answer(query dnsmessage.Message) ([]byte, error) {
	question := query.Questions[0]
	name := question.Name.String()
	d.mu.Lock()
	d.asked = append(d.asked, name[:len(name)-1])
	d.mu.Unlock()
	reply := dnsmessage.Message{
		Header:    dnsmessage.Header{ID: query.ID, Response: true, RecursionAvailable: true},
		Questions: query.Questions,
	}
	if question.Type == dnsmessage.TypeA {
		reply.Answers = []dnsmessage.Resource{{
			Header: dnsmessage.ResourceHeader{Name: question.Name, Class: dnsmessage.ClassINET},
			Body:   &dnsmessage.AResource{A: [4]byte{127, 0, 0, 1}},
		}}
	}
	return reply.Pack()
}
