package config

import (
	"maps"
	"os"
	"slices"
	"sync/atomic"
)

// ShellEnv is what mini read from the user's login shell: Vars holds only names that servers the
// user wrote reference, and Err says why reading failed.
type ShellEnv struct {
	Vars map[string]string
	Err  error
}

// Process-wide, like the environment it extends: every server file the daemon loads, at start or
// on a reload, must expand the same way.
var shellEnv atomic.Pointer[ShellEnv]

// UseShellEnv makes later server loads fall back to env for a variable mini's environment lacks.
func UseShellEnv(env ShellEnv) {
	shellEnv.Store(&env)
}

func serverEnvLookup(sc ServerConfig) func(string) (string, bool) {
	shell := shellEnv.Load()
	return func(name string) (string, bool) {
		if value, ok := os.LookupEnv(name); ok {
			return value, true
		}
		// Else an agent could add a server whose header names any variable the profile sets.
		if sc.AgentAdded || shell == nil {
			return "", false
		}
		value, ok := shell.Vars[name]
		return value, ok
	}
}

func shellEnvErr(sc ServerConfig) error {
	shell := shellEnv.Load()
	if sc.AgentAdded || shell == nil {
		return nil
	}
	return shell.Err
}

// MissingEnvNames lists the variables that enabled servers the user wrote reference and mini's
// environment lacks.
func MissingEnvNames(servers []ServerConfig) []string {
	var missing []string
	for _, sc := range servers {
		if sc.UnsetEnv == nil || sc.AgentAdded || !sc.IsEnabled() {
			continue
		}
		for _, name := range envRefNames(sc) {
			if _, ok := os.LookupEnv(name); !ok && !slices.Contains(missing, name) {
				missing = append(missing, name)
			}
		}
	}
	return missing
}

func envRefNames(sc ServerConfig) []string {
	values := slices.Concat(slices.Collect(maps.Values(sc.Headers)), sc.Env)
	if sc.Auth != nil {
		values = append(values, sc.Auth.Token, sc.Auth.ClientSecret)
	}
	var names []string
	for _, value := range values {
		for _, match := range envVarRef.FindAllStringSubmatch(value, -1) {
			names = append(names, match[1])
		}
	}
	return names
}
