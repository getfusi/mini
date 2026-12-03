//go:build integration

package install_test

import (
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// wgetContainer is a Linux image whose wget install.sh falls back to once curl is gone.
type wgetContainer struct {
	name, image, removeCurl string
}

var wgetContainers = []wgetContainer{
	{name: "BusyBox wget", image: "alpine:3"},
	// Debian's slim image has no wget; this bookworm image ships GNU wget and curl.
	{name: "GNU wget", image: "golang:1.26.1-bookworm", removeCurl: "rm -f /usr/bin/curl"},
}

// httptest's certificate names only example.com and 127.0.0.1, hence the hosts entry off Linux.
const containerScript = `set -e
$REMOVE_CURL
printf '%s\n' "$CA" >> /etc/ssl/certs/ca-certificates.crt
if [ -n "$EXAMPLE_COM_IS_HOST" ]; then
	echo "$(getent hosts host.docker.internal | awk '{ print $1 }') example.com" >> /etc/hosts
fi
sh -s
cat "$MINI_INSTALL_DIR/mini"`

func TestIntegrationInstall_Wget_InstallsTheLatestRelease(t *testing.T) {
	forEachWget(t, func(t *testing.T, c wgetContainer) {
		out, err := c.runInstall(t, newRelease(t))

		if err != nil || !strings.Contains(out, "Installed mini "+version) ||
			!strings.HasSuffix(out, "the mini binary") {
			t.Fatalf("install.sh with %s: err %v, output:\n%s\nwant the release installed", c.name, err, out)
		}
	})
}

func TestIntegrationInstall_WgetLatestIsNotFound_SaysSo(t *testing.T) {
	forEachWget(t, func(t *testing.T, c wgetContainer) {
		missing := httptest.NewTLSServer(http.NotFoundHandler())
		t.Cleanup(missing.Close)

		out, err := c.runInstall(t, release{URL: missing.URL, caFile: caFileFor(t, missing)})

		if err == nil || !strings.HasPrefix(out, "mini install: no release found at ") ||
			!strings.HasSuffix(out, " (HTTP 404)\n") || strings.Count(out, "\n") != 1 {
			t.Fatalf(
				"install.sh with %s against a 404 /latest: err %v, output:\n%s\nwant only that no release was found",
				c.name,
				err,
				out,
			)
		}
	})
}

func TestIntegrationInstall_WgetUnreachable_NamesTheErrorNotAMissingRelease(t *testing.T) {
	forEachWget(t, func(t *testing.T, c wgetContainer) {
		gone := httptest.NewTLSServer(http.NotFoundHandler())
		caFile := caFileFor(t, gone)
		gone.Close()

		out, err := c.runInstall(t, release{URL: gone.URL, caFile: caFile})

		if err == nil || !strings.HasPrefix(out, "mini install: couldn't reach ") || strings.Count(out, "\n") != 1 {
			t.Fatalf(
				"install.sh with %s against a closed port: err %v, output:\n%s\nwant only one line naming wget's error",
				c.name,
				err,
				out,
			)
		}
	})
}

func TestIntegrationInstall_WgetRedirectToHTTP_IsRefused(t *testing.T) {
	forEachWget(t, func(t *testing.T, c wgetContainer) {
		plain := newPlainRelease(t)
		_, plainPort, err := net.SplitHostPort(strings.TrimPrefix(plain.URL, "http://"))
		if err != nil {
			t.Fatal(err)
		}
		secure := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			host, _, _ := net.SplitHostPort(r.Host) //nolint:errcheck // wget always sends host:port here
			http.Redirect(w, r, "http://"+net.JoinHostPort(host, plainPort)+r.URL.Path, http.StatusFound)
		}))
		t.Cleanup(secure.Close)

		out, err := c.runInstall(t, release{URL: secure.URL, caFile: caFileFor(t, secure)})

		if err == nil || !strings.Contains(out, "refused a redirect to an http:// URL") {
			t.Fatalf("install.sh with %s redirected to http: err %v, output:\n%s\nwant a refusal", c.name, err, out)
		}
	})
}

// forEachWget skips an image that isn't present rather than pull it, so the suite never needs the network.
func forEachWget(t *testing.T, test func(*testing.T, wgetContainer)) {
	t.Helper()
	for _, c := range wgetContainers {
		t.Run(c.name, func(t *testing.T) {
			if err := exec.Command("docker", "image", "inspect", c.image).Run(); err != nil {
				t.Skipf("needs docker with the %s image present: %v", c.image, err)
			}
			test(t, c)
		})
	}
}

func (c wgetContainer) runInstall(t *testing.T, r release) (string, error) {
	t.Helper()
	script, err := os.ReadFile(filepath.Join("..", "..", "install.sh")) //fileiolint:allow the script under test
	if err != nil {
		t.Fatal(err)
	}
	ca, err := os.ReadFile(r.caFile) //fileiolint:allow the test server's certificate
	if err != nil {
		t.Fatal(err)
	}
	args := []string{
		"run", "--rm", "-i", "-e", "CA=" + string(ca), "-e", "MINI_INSTALL_DIR=/opt/mini",
		"-e", "REMOVE_CURL=" + c.removeCurl,
	}
	args = append(args, hostNetworkArgs(r.URL)...)
	cmd := exec.Command("docker", append(args, c.image, "sh", "-c", containerScript)...)
	cmd.Stdin = strings.NewReader(string(script))
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// hostNetworkArgs lets the container reach the test server on the host's loopback: Linux shares the
// host's network, while Docker Desktop and colima forward host.docker.internal to it.
func hostNetworkArgs(url string) []string {
	if runtime.GOOS == "linux" {
		return []string{"--network", "host", "-e", "MINI_RELEASES_URL=" + url}
	}
	return []string{
		"-e", "EXAMPLE_COM_IS_HOST=1",
		"-e", "MINI_RELEASES_URL=" + strings.Replace(url, "127.0.0.1", "example.com", 1),
	}
}
