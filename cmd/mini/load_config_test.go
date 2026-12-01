package main

import (
	"io"
	"testing"
)

func TestLoadOneServer_anUnknownName_saysSoAsMiniConfigDoes(t *testing.T) {
	_, _, err := loadOneServer(t.TempDir(), "ghost", io.Discard)
	want := `no server named "ghost"; run "mini ls" to see your servers`
	if err == nil || err.Error() != want {
		t.Fatalf("loadOneServer(ghost) error = %v, want %q", err, want)
	}
}
