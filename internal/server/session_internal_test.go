//go:build test

package server

import (
	"testing"
	"time"

	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/transport"
)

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

func TestSession_ForgetAndCloseConn_keepsAConnectionStoredAfterTheFailedOne(t *testing.T) {
	s := newSession(clock.NewFake())
	u := upstreamNamed("srv")
	older, newer := &transport.FakeConnection{}, &transport.FakeConnection{}
	s.SetConn(u, newer)

	s.ForgetAndCloseConn(u, older)

	if s.Conn(u) != newer {
		t.Error("the newer connection was forgotten, want it kept because only the older one failed")
	}
	if newer.Closed {
		t.Error("the newer connection was closed, want it left open")
	}
	if !older.Closed {
		t.Error("the failed older connection was left open, want it closed")
	}
}

func TestSessionSetFolder_ignoresAFolderItCannotStartAServerIn(t *testing.T) {
	session := newSession(clock.NewFake())
	session.setServerFolder("%2Fwork%2Fprojeto%20%C3%A9")
	for _, header := range []string{"", "relative%2Ffolder", "%2Fbad%zz"} {
		session.setServerFolder(header)
	}
	if got, want := session.allowedServerFolder().path, "/work/projeto é"; got != want {
		t.Errorf("folder = %q, want %q kept", got, want)
	}
}
