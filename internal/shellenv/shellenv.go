// Package shellenv reads variables from the user's login shell, for a mini started by an app that
// never read the user's shell profile.
package shellenv

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// Timeout bounds how long a shell profile may take to load.
const Timeout = 10 * time.Second

const maxOutput = 8 << 20

type Params struct {
	Shell   string
	Names   []string
	Timeout time.Duration
}

// Read runs Shell as an interactive login shell, the way a new terminal does, and returns the
// values it sets for Names. Every other variable is dropped.
func Read(ctx context.Context, p Params) (map[string]string, error) {
	marker, err := newMarker()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, p.Timeout)
	defer cancel()
	out, runErr := runShell(ctx, p.Shell, printEnvScript(marker))
	env, ok := parseEnv(out, marker)
	if !ok {
		return nil, describeFailure(
			failure{Params: p, RunErr: runErr, TimedOut: errors.Is(ctx.Err(), context.DeadlineExceeded)},
		)
	}
	return pick(env, p.Names), nil
}

func newMarker() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("read your shell profile: %w", err)
	}
	return "mini-env-" + hex.EncodeToString(b), nil
}

// The marker on both sides of the environment tells it apart from whatever the profile prints
// before it, and from .zlogout's output after it. `command` skips aliases and functions the
// profile may define with these names.
func printEnvScript(marker string) string {
	return fmt.Sprintf("command printf '%%s' %s; command env -0; command printf '%%s' %s", marker, marker)
}

func parseEnv(out []byte, marker string) (map[string]string, bool) {
	_, rest, ok := bytes.Cut(out, []byte(marker))
	if !ok {
		return nil, false
	}
	block, _, ok := bytes.Cut(rest, []byte(marker))
	if !ok {
		return nil, false
	}
	env := map[string]string{}
	for entry := range strings.SplitSeq(string(block), "\x00") {
		if name, value, ok := strings.Cut(entry, "="); ok && name != "" {
			env[name] = value
		}
	}
	return env, true
}

func pick(env map[string]string, names []string) map[string]string {
	found := map[string]string{}
	for _, name := range names {
		if value, ok := env[name]; ok {
			found[name] = value
		}
	}
	return found
}

type failure struct {
	Params
	RunErr   error
	TimedOut bool
}

// The shell's own output can hold values, so a failure is described from its exit alone.
func describeFailure(f failure) error {
	var exit *exec.ExitError
	switch {
	case f.TimedOut:
		return fmt.Errorf("%s timed out after %v", f.Shell, f.Timeout)
	case errors.As(f.RunErr, &exit) && exit.ExitCode() > 0:
		return fmt.Errorf("%s exited with status %d", f.Shell, exit.ExitCode())
	case errors.As(f.RunErr, &exit):
		return fmt.Errorf("%s was stopped by a signal", f.Shell)
	case f.RunErr != nil && !errors.Is(f.RunErr, exec.ErrWaitDelay):
		return fmt.Errorf("can't run %s: %w", f.Shell, f.RunErr)
	}
	return fmt.Errorf("%s didn't print its environment", f.Shell)
}

type cappedBuffer struct {
	bytes.Buffer
}

// Write reports every byte written, so a profile that prints too much isn't killed by a broken pipe.
func (b *cappedBuffer) Write(p []byte) (int, error) {
	if room := maxOutput - b.Len(); room > 0 {
		b.Buffer.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}
