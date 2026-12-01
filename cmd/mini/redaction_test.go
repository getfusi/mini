package main

import (
	"bytes"
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/config"
)

func TestPrintNotice_anErrorWithACredentialedURL_printsItWithoutThem(t *testing.T) {
	var out bytes.Buffer
	err := &url.Error{Op: "Post", URL: "http://demo:***@127.0.0.1:1/mcp?api_key=SECRETKEY", Err: errors.New("EOF")}

	printNotice(&out, "mini: %v\n", err)

	if got := out.String(); strings.Contains(got, "SECRETKEY") || strings.Contains(got, "demo:") ||
		!strings.Contains(got, "http://127.0.0.1:1/mcp") {
		t.Errorf("printed %q, want the URL's scheme, host and path only", got)
	}
}

func TestServerTarget_aURLWithCredentials_showsItWithoutThem(t *testing.T) {
	got := serverTarget(config.ServerConfig{URL: "https://demo:hunter2@mcp.example.test/mcp?api_key=SECRETKEY"})

	if got != "https://mcp.example.test/mcp" {
		t.Errorf("server column = %q, want https://mcp.example.test/mcp", got)
	}
}
