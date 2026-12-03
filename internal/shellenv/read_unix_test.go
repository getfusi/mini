//go:build !windows

package shellenv

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/getfusi/mini/internal/testutil"
)

func fakeLoginShell(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fake-shell")
	testutil.WriteFile(t, path, "#!/bin/sh\n"+body+"\n"+`[ "$1 $2 $3" = "-i -l -c" ] || exit 64`+"\neval \"$4\"\n")
	if err := os.Chmod(path, 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func readFake(t *testing.T, shell string, timeout time.Duration) (map[string]string, error) {
	t.Helper()
	return Read(context.Background(), Params{
		Shell: shell, Names: []string{"MINI_TEST_PROFILE_A", "MINI_TEST_PROFILE_B"}, Timeout: timeout,
	})
}

func TestRead_ReturnsOnlyNamedVariablesTheProfileSets(t *testing.T) {
	shell := fakeLoginShell(t, `echo "profile noise"
export MINI_TEST_PROFILE_A='synthetic
value=with=equals' MINI_TEST_PROFILE_UNNAMED=other`)
	got, err := readFake(t, shell, 5*time.Second)
	if want := map[string]string{"MINI_TEST_PROFILE_A": "synthetic\nvalue=with=equals"}; err != nil ||
		!maps.Equal(got, want) {
		t.Fatalf("Read = %q, %v; want %q", got, err, want)
	}
}

func TestRead_Failure_SaysWhyWithoutTheShellsOutput(t *testing.T) {
	cases := map[string]struct{ body, want string }{
		"exit status": {body: "echo MINI_TEST_PROFILE_A=leaked; exit 3", want: "exited with status 3"},
		"no command":  {body: "echo MINI_TEST_PROFILE_A=leaked; exit 0", want: "didn't print its environment"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			shell := fakeLoginShell(t, tc.body)
			_, err := readFake(t, shell, 5*time.Second)
			if err == nil || err.Error() != shell+" "+tc.want || strings.Contains(err.Error(), "leaked") {
				t.Fatalf("Read error = %v, want %q", err, shell+" "+tc.want)
			}
		})
	}
}

func TestRead_MissingShell_SaysItCantRunIt(t *testing.T) {
	shell := filepath.Join(t.TempDir(), "no-such-shell")
	if _, err := readFake(t, shell, 5*time.Second); err == nil || !strings.HasPrefix(err.Error(), "can't run "+shell) {
		t.Fatalf("Read error = %v, want can't run %s", err, shell)
	}
}

func TestRead_HangingProfile_TimesOutAndStopsWhatItStarted(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	shell := fakeLoginShell(t, "sleep 3600 & echo $! > "+pidFile+"; wait")
	_, err := readFake(t, shell, 2*time.Second)
	if err == nil || err.Error() != shell+" timed out after 2s" {
		t.Fatalf("Read error = %v, want a timeout", err)
	}
	pid, convErr := strconv.Atoi(strings.TrimSpace(string(testutil.ReadFile(t, pidFile))))
	if convErr != nil {
		t.Fatal(convErr)
	}
	for deadline := time.Now().Add(2 * time.Second); !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH); {
		if time.Now().After(deadline) {
			t.Fatalf("pid %d, which the profile started, still runs after the shell timed out", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
