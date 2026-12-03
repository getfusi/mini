package config

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

type UnsetEnvError struct {
	Field    string
	Names    []string
	ShellErr error
	// File, when set, is named in the remedy; a config not read from a file has none to name.
	File string
}

func (e *UnsetEnvError) Error() string {
	verb := "isn't"
	if len(e.Names) > 1 {
		verb = "aren't"
	}
	msg := fmt.Sprintf("%s: %s %s set where mini runs", e.Field, strings.Join(e.Names, ", "), verb)
	if e.ShellErr != nil {
		msg += ", and reading your shell profile failed: " + e.ShellErr.Error()
	}
	if e.File != "" {
		msg += "; " + UnsetEnvRemedy(e.Names, e.File)
	}
	return msg
}

// UnsetEnvRemedy says how to supply variables mini runs without: `mini daemon restart` starts mini with the
// caller's environment, whether or not mini is running.
func UnsetEnvRemedy(names []string, file string) string {
	it := "it"
	if len(names) > 1 {
		it = "them"
	}
	return fmt.Sprintf(
		"export %s and run `mini daemon restart`, or write %s into %s",
		strings.Join(names, " "),
		it,
		file,
	)
}

func expandEnvValue(field, value string, lookup func(string) (string, bool)) (string, error) {
	var missing []string
	expanded := envVarRef.ReplaceAllStringFunc(value, func(ref string) string {
		name := ref[2 : len(ref)-1]
		if expanded, ok := lookup(name); ok {
			return expanded
		}
		if !slices.Contains(missing, name) {
			missing = append(missing, name)
		}
		return ref
	})
	if len(missing) > 0 {
		return "", &UnsetEnvError{Field: field, Names: missing}
	}
	return expanded, nil
}

// UnsetEnvRefs reports the first field whose ${VAR} references aren't set where mini runs.
func UnsetEnvRefs(sc ServerConfig) error {
	sc.Headers = maps.Clone(sc.Headers)
	sc.Env = slices.Clone(sc.Env)
	return expandEnvFields(&sc)
}

// Only for a config fresh from its file: a value merged in later, like an OAuth server's client secret, must never be expanded.
func expandServerEnv(sc *ServerConfig, path string) {
	expanded := *sc
	expanded.Headers = maps.Clone(sc.Headers)
	expanded.Env = slices.Clone(sc.Env)
	if err := expandEnvFields(&expanded); err != nil {
		var unset *UnsetEnvError
		if errors.As(err, &unset) {
			unset.ShellErr, unset.File = shellEnvErr(*sc), path
		}
		sc.UnsetEnv = fmt.Errorf("server %s: %w", sc.Name, err)
		return
	}
	*sc = expanded
}

func expandEnvFields(sc *ServerConfig) error {
	lookup := serverEnvLookup(*sc)
	for name, value := range sc.Headers {
		if err := expandField(lookup, "headers."+name, &value); err != nil {
			return err
		}
		sc.Headers[name] = value
	}
	for i := range sc.Env {
		if err := expandField(lookup, fmt.Sprintf("env[%d]", i), &sc.Env[i]); err != nil {
			return err
		}
	}
	if sc.Auth == nil {
		return nil
	}
	auth := *sc.Auth
	sc.Auth = &auth
	if err := expandField(lookup, "auth.token", &auth.Token); err != nil {
		return err
	}
	return expandField(lookup, "auth.client_secret", &auth.ClientSecret)
}

func expandField(lookup func(string) (string, bool), field string, value *string) error {
	expanded, err := expandEnvValue(field, *value, lookup)
	if err != nil {
		return err
	}
	*value = expanded
	return nil
}

func checkUnexpandedFields(sc ServerConfig) error {
	names := []string{"url", "command"}
	values := []string{sc.URL, sc.Command}
	for i, arg := range sc.Args {
		names = append(names, fmt.Sprintf("args[%d]", i))
		values = append(values, arg)
	}
	for i, value := range values {
		if ref := envVarRef.FindString(value); ref != "" {
			return fmt.Errorf(
				"server %s: %s: %s isn't expanded; ${VAR} is only expanded in headers, env, auth.token and auth.client_secret",
				sc.Name,
				names[i],
				ref,
			)
		}
	}
	return nil
}
