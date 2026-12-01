//go:build integration

// Package install_test runs install.sh against fake release servers.
package install_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

const version = "9.9.9"

func TestIntegrationInstall_PlantedStagingSymlink_LeavesItsTargetAlone(t *testing.T) {
	releases := newRelease(t)
	dir := t.TempDir()
	victim := filepath.Join(t.TempDir(), "victim")
	writeFile(t, victim, "untouched")
	if err := os.Symlink(victim, filepath.Join(dir, ".mini.new")); err != nil {
		t.Fatal(err)
	}

	out, err := runInstall(t, installRun{releasesURL: releases.URL, dir: dir, caFile: releases.caFile})
	if err != nil {
		t.Fatalf("install.sh failed: %v\n%s", err, out)
	}

	if got := readFile(t, victim); got != "untouched" {
		t.Errorf("symlink target now holds %q; install.sh wrote through the planted .mini.new", got)
	}
	if info, err := os.Lstat(filepath.Join(dir, "mini")); err != nil || !info.Mode().IsRegular() {
		t.Fatalf("installed mini: %v, err %v; want a regular file", info, err)
	}
	if got := readFile(t, filepath.Join(dir, "mini")); got != "the mini binary" {
		t.Errorf("installed mini holds %q, want the release's binary", got)
	}
	if !strings.Contains(out, "Run `mini init` to set it up.") {
		t.Errorf("install output %q doesn't give the next step", out)
	}
	if staged, _ := filepath.Glob(filepath.Join(dir, ".mini.*")); len(staged) != 1 {
		t.Errorf("staging files left in the install dir: %v, want only the planted .mini.new", staged)
	}
}

func TestIntegrationInstall_HTTPReleasesURL_IsRefused(t *testing.T) {
	plain := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(plain.Close)

	out, err := runInstall(t, installRun{releasesURL: plain.URL, dir: t.TempDir()})

	if err == nil || !strings.Contains(out, "https") {
		t.Fatalf("install.sh with an http releases URL: err %v, output %q; want a refusal naming https", err, out)
	}
}

func TestIntegrationInstall_RedirectToHTTP_IsRefused(t *testing.T) {
	plain := newPlainRelease(t)
	secure := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, plain.URL+r.URL.Path, http.StatusFound)
	}))
	t.Cleanup(secure.Close)
	dir := t.TempDir()

	out, err := runInstall(t, installRun{releasesURL: secure.URL, dir: dir, caFile: caFileFor(t, secure)})

	if err == nil {
		t.Fatalf("install.sh followed a redirect to http and succeeded:\n%s", out)
	}
	if _, statErr := os.Stat(filepath.Join(dir, "mini")); !os.IsNotExist(statErr) {
		t.Errorf("mini was installed from an http download (stat err %v)", statErr)
	}
}

func TestIntegrationInstall_LatestRelease_IsFoundAndInstalled(t *testing.T) {
	releases := newRelease(t)
	dir := t.TempDir()

	out, err := runInstall(
		t,
		installRun{releasesURL: releases.URL, dir: dir, caFile: releases.caFile, findLatest: true},
	)

	if err != nil || !strings.Contains(out, "Installed mini "+version) {
		t.Fatalf("install.sh without MINI_VERSION: err %v, output %q; want the latest release installed", err, out)
	}
}

func TestIntegrationInstall_LatestIsNotFound_SaysSoInOneLine(t *testing.T) {
	missing := httptest.NewTLSServer(http.NotFoundHandler())
	t.Cleanup(missing.Close)

	out, err := runInstall(t, installRun{
		releasesURL: missing.URL, dir: t.TempDir(), caFile: caFileFor(t, missing),
		findLatest: true,
	})

	want := "mini install: no release found at " + missing.URL + " (HTTP 404)\n"
	if err == nil || out != want {
		t.Fatalf("install.sh against a 404 /latest: err %v, output %q; want only %q", err, out, want)
	}
}

func TestIntegrationInstall_ServerUnreachable_NamesTheErrorNotAMissingRelease(t *testing.T) {
	gone := httptest.NewTLSServer(http.NotFoundHandler())
	caFile := caFileFor(t, gone)
	gone.Close()

	out, err := runInstall(t, installRun{releasesURL: gone.URL, dir: t.TempDir(), caFile: caFile, findLatest: true})

	if err == nil || !strings.HasPrefix(out, "mini install: couldn't reach "+gone.URL+"/latest: curl: ") ||
		strings.Count(out, "\n") != 1 {
		t.Fatalf("install.sh against a closed port: err %v, output %q; want one line naming curl's error", err, out)
	}
}

type release struct {
	URL    string
	caFile string
}

func newRelease(t *testing.T) release {
	t.Helper()
	srv := httptest.NewTLSServer(releaseHandler(t))
	t.Cleanup(srv.Close)
	return release{URL: srv.URL, caFile: caFileFor(t, srv)}
}

func newPlainRelease(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(releaseHandler(t))
	t.Cleanup(srv.Close)
	return srv
}

func releaseHandler(t *testing.T) http.Handler {
	t.Helper()
	archive := tarGz(t, "the mini binary")
	sum := sha256.Sum256(archive)
	mux := http.NewServeMux()
	var checksums strings.Builder
	for _, platform := range slices.Compact(slices.Sorted(slices.Values(
		[]string{runtime.GOOS + "_" + runtime.GOARCH, "linux_amd64", "linux_arm64"}))) {
		archiveName := fmt.Sprintf("mini_%s_%s.tar.gz", version, platform)
		fmt.Fprintf(&checksums, "%s  %s\n", hex.EncodeToString(sum[:]), archiveName)
		mux.HandleFunc("/download/v"+version+"/"+archiveName, func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write(archive) //nolint:errcheck // the script under test reports a short read
		})
	}
	mux.HandleFunc("/download/v"+version+"/checksums.txt", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(checksums.String())) //nolint:errcheck // the script under test reports a short read
	})
	mux.HandleFunc("/latest", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/tag/v"+version, http.StatusFound)
	})
	mux.HandleFunc("/tag/v"+version, func(http.ResponseWriter, *http.Request) {})
	return mux
}

func tarGz(t *testing.T, binary string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "mini", Mode: 0o755, Size: int64(len(binary))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte(binary)); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func caFileFor(t *testing.T, srv *httptest.Server) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ca.pem")
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	writeFile(t, path, string(cert))
	return path
}

type installRun struct {
	releasesURL, dir, caFile string
	findLatest               bool
}

func runInstall(t *testing.T, r installRun) (string, error) {
	t.Helper()
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("needs curl")
	}
	script, err := filepath.Abs("../../install.sh")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", script)
	cmd.Env = append(os.Environ(), "MINI_INSTALL_DIR="+r.dir, "MINI_RELEASES_URL="+r.releasesURL,
		"CURL_CA_BUNDLE="+r.caFile)
	if !r.findLatest {
		cmd.Env = append(cmd.Env, "MINI_VERSION="+version)
	}
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func writeFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil { //fileiolint:allow test fixture
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path) //fileiolint:allow reading what install.sh wrote
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
