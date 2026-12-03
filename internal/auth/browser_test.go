//go:build test

package auth

import (
	"slices"
	"testing"
)

func TestUnixBrowserCommand_URLRemainsSeparateFromShellCommand(t *testing.T) {
	browserCmd := `browser --profile "work profile"`
	url := "http://example.com?a=1&b=$(echo injected)&c=hello world"

	cmd := unixBrowserCommand(browserCmd, url)

	want := []string{"sh", "-c", browserCmd + ` "$1"`, "--", url}
	if !slices.Equal(cmd.Args, want) {
		t.Fatalf("browser arguments = %q, want %q", cmd.Args, want)
	}
}

func TestPlatformBrowserCommand_URLIsOneArgumentWithNoShell(t *testing.T) {
	url := "https://auth.example/authorize?x=1&calc.exe&client_id=c&state=s"
	for goos, want := range map[string][]string{
		"darwin":  {"open", url},
		"linux":   {"xdg-open", url},
		"windows": {"rundll32", "url.dll,FileProtocolHandler", url},
	} {
		t.Run(goos, func(t *testing.T) {
			cmd := platformBrowserCommand(goos, url)

			if !slices.Equal(cmd.Args, want) {
				t.Errorf("browser arguments = %q, want %q", cmd.Args, want)
			}
		})
	}
}
