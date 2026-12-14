//go:build test

package server

import (
	"testing"
	"time"

	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/transport"
)

func upstreamNamed(name string) *upstreamServer {
	return &upstreamServer{cfg: config.ServerConfig{Name: name}}
}

func TestSession_Conn_nilWhenEmpty(t *testing.T) {
	s := newSession(clock.NewFake())
	if conn := s.Conn(upstreamNamed("anyserver")); conn != nil {
		t.Errorf("expected nil for empty session, got %v", conn)
	}
}

func TestSession_idleDuration_trueWhenOld(t *testing.T) {
	fakeClock := clock.NewFake()
	s := newSession(fakeClock)
	fakeClock.Advance(2 * time.Hour)
	if _, ok := s.idleDuration(fakeClock.Now().Add(-time.Hour)); !ok {
		t.Error("expected idleDuration to return true for future deadline")
	}
}

func TestSession_idleDuration_falseAfterTouch(t *testing.T) {
	fakeClock := clock.NewFake()
	s := newSession(fakeClock)
	s.touch()
	if _, ok := s.idleDuration(fakeClock.Now().Add(-time.Hour)); ok {
		t.Error("expected idleDuration to return false after recent touch")
	}
}

func TestSession_Close_closesConns(t *testing.T) {
	s := newSession(clock.NewFake())
	fake := &transport.FakeConnection{}
	s.SetConn(upstreamNamed("srv"), fake)
	s.Close()
	if !fake.Closed {
		t.Error("expected connection to be closed after session Close")
	}
}
