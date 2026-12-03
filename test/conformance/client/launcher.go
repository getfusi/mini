package main

import (
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
)

// followLauncherArg makes the client stand in for the login browser. mini hands its browser a private
// file:// page that forwards to the login URL by meta refresh, which curl -L never follows.
const followLauncherArg = "follow-launcher"

const launcherFetchTimeout = 20 * time.Second

var launcherRefresh = regexp.MustCompile(`<meta http-equiv="refresh" content="0;url=([^"]*)">`)

// loginBrowserCommand runs this client again, quoted for the sh -c that mini runs a browser command through.
func loginBrowserCommand() (string, error) {
	self, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("find the conformance client: %w", err)
	}
	return shellQuote(self) + " " + followLauncherArg, nil
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// followLauncher opens the launcher page's target as a browser would. The suite's authorization servers
// approve every request, so following the redirects completes a login.
func followLauncher(launcher string) error {
	target, err := readLauncherTarget(launcher)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), launcherFetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, http.NoBody)
	if err != nil {
		return fmt.Errorf("follow launcher: %w", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("follow launcher: %w", err)
	}
	defer func() { _ = resp.Body.Close() }() //nolint:errcheck // the body is only drained
	_, err = io.Copy(io.Discard, resp.Body)
	return err
}

func readLauncherTarget(launcher string) (string, error) {
	u, err := url.Parse(launcher)
	if err != nil || u.Scheme != "file" {
		return "", fmt.Errorf("follow launcher: %q isn't a file URL", launcher)
	}
	page, err := os.ReadFile(u.Path)
	if err != nil {
		return "", fmt.Errorf("follow launcher: %w", err)
	}
	return launcherTarget(page)
}

func launcherTarget(page []byte) (string, error) {
	match := launcherRefresh.FindSubmatch(page)
	if match == nil {
		return "", errors.New("follow launcher: the page has no meta refresh")
	}
	return html.UnescapeString(string(match[1])), nil
}
