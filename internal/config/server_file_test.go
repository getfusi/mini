package config_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/testutil"
)

func TestValidateServerFile_aTokenTypedInTheWrongPlaceIsNotRepeated(t *testing.T) {
	const path = "/cfg/servers/svc.yaml"
	cases := map[string]struct{ settings, want string }{
		"in header names": {
			"headers:\n  X-Good: a\n  X-Bad:SECRET: b\n  Y-Bad:SECRET: c\n  X Api Key: d\n",
			path + ": invalid header name on lines 4, 5 and 6; use a name like X-API-Key, then a colon and a space",
		},
		"in auth.header": {
			"auth: {type: apikey, header: 'X-Key: SECRET', token: x}\n",
			path + ": auth.header must be only a header's name, like X-API-Key",
		},
		"in a key that is there twice": {
			"headers: {X-Key:SECRET, X-Key:SECRET}\n",
			path + ": line 2 repeats a setting from line 2; delete one",
		},
		"in new_tools": {
			"permissions: {new_tools: SECRET}\n",
			"invalid permissions in " + path + ": new_tools must be enabled or disabled",
		},
		"in a tool's permission": {
			"permissions: {tools: {get: SECRET}}\n",
			"invalid permissions in " + path + ": tools.get must be enabled or disabled",
		},
		"in a permission's tool name": {
			"permissions: {tools: {get:SECRET}}\n",
			"invalid permissions in " + path + ": each line under tools must be a tool name, a colon, a space and enabled",
		},
		"in a timeout": {
			"tool_timeout: SECRET\n",
			"invalid tool_timeout in " + path + ": use a number and a unit, like 30s or 5m, or 0 for no limit",
		},
		"in a tool name that is there twice under projections": {
			"projections:\n  get:SECRET: {}\n  get:SECRET: {}\n",
			path + ": line 4 repeats a setting from line 3; delete one",
		},
		"in a projection option": {
			"projections: {get: {exclude:SECRET}}\n",
			path + ": projection get: unknown projection option on line 2; options are alias, exclude,",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			err := config.ValidateServerFile(path, []byte("url: https://x.test\n"+tc.settings))
			if err == nil || !strings.HasPrefix(err.Error(), tc.want) || strings.Contains(err.Error(), "SECRET") {
				t.Errorf("error = %v, want it to start with %q and not hold SECRET", err, tc.want)
			}
		})
	}
}

func TestValidateServerFile_mistakesInHowItIsWrittenSayHowToFixThem(t *testing.T) {
	const (
		path        = "/cfg/servers/svc.yaml"
		eachSetting = "; write each setting on its own line, like name: value, " +
			"and indent the ones inside a group such as headers"
		list   = "; write each item on its own line after a dash, like - value, or - NAME=value in env"
		quotes = "; check for a missing or extra quote, comma, ] or }"
		symbol = "; check its spaces, and put quotes around a value that starts with a symbol"
		colons = "; check for a missing space after a colon, two settings on one line, extra indentation, " +
			"or a value that needs quotes because it contains a colon"
		lineUp    = "; line up its settings, and check its quotes, commas and dashes"
		backslash = "; use single quotes, not double, around a value that contains a \\"
	)
	cases := map[string]struct{ settings, want string }{
		"no space, alone":          {"headers:\n  Auth:SECRET\n", "mistake on line 3" + eachSetting},
		"no space, before a line":  {"headers:\n  Auth:SECRET\n  X: a\n", "mistake on or above line 4" + colons},
		"no space, after a line":   {"headers:\n  X: a\n  Auth:SECRET\n", "mistake on line 4" + eachSetting},
		"a list of settings":       {"headers:\n  - Auth: SECRET\n", "line 3 can't be a list" + eachSetting},
		"settings for a list":      {"env:\n  TOKEN: SECRET\n", "line 3 must be a list" + list},
		"a list on its key's line": {"args: - SECRET\n", "mistake on line 2" + list},
		"a list for one value":     {"url: [SECRET]\n", "line 2 must be one value, not a list or a group of settings"},
		"a word for true or false": {"enabled: SECRET\n", "line 2 must be true or false"},
		"a word for a number":      {"auth: {callback_port: SECRET}\n", "line 2 must be a whole number"},
		"a setting twice": {
			"tool_timeout: 5s\ntool_timeout: 9s\n",
			"line 3 repeats a setting from line 2; delete one",
		},
		"an unclosed [":            {"args: [a, SECRET\ntool_timeout: 5s\n", "mistake around line 2" + quotes},
		"an unclosed [ at the end": {"args: [a, SECRET\n", "mistake on or before line 2" + quotes},
		"an unclosed quote":        {"headers:\n  Auth: \"SECRET\n  X: a\n", "mistake on or near line 3" + quotes},
		"a backslash in quotes":    {"url: \"D:\\mcp\"\n", "mistake on line 2" + backslash},
		"a Windows path in quotes": {"url: \"C:\\Users\\SECRET\"\nargs: [a]\n", "mistake on line 2" + backslash},
		"a tab":                    {"headers:\n\tAuth: SECRET\n", "line 3 is indented with a tab; use spaces"},
		"a tab the parser finds early": {
			"headers:\n  X: a\n\tAuth: SECRET\n",
			"line 4 is indented with a tab; use spaces",
		},
		"a value that starts with @": {"args: @SECRET\n\t\n", "mistake on or near line 2" + symbol},
		"a value that starts with >": {"url: >SECRET\nargs: [a]\n", "mistake on or near line 2" + symbol},
		"a value that starts with *": {"tool_timeout: *SECRET\n", "mistake in the file" + symbol},
		"uneven indentation": {
			"headers:\n    X: a\n  Auth: SECRET\n",
			"mistake in the group of settings around line 4" + lineUp,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			err := config.ValidateServerFile(path, []byte("command: echo\n"+tc.settings))
			if want := path + ": " + tc.want; err == nil || err.Error() != want {
				t.Errorf("error = %v, want %q", err, want)
			}
		})
	}
}

func TestValidateServerFile_onlyAnASCIIHostIsAccepted(t *testing.T) {
	const path = "/cfg/servers/svc.yaml"
	refusal := func(char string) string {
		return path + ": url: the host contains " + char + `, which is outside a-z, 0-9, "-" and "."; ` +
			"check the spelling, or write the host in its xn-- form"
	}
	cases := map[string]struct{ url, want string }{
		"a dotted capital I":              {"https://mcp.l\u0130near.app/mcp", refusal("U+0130")},
		"a Kelvin sign":                   {"https://mcp.slac\u212a.com/mcp", refusal("U+212A")},
		"a percent-encoded letter":        {"https://mcp.l%C4%B0near.app/mcp", refusal("U+0130")},
		"an international name":           {"https://b\u00fccher.example/mcp", refusal("U+00FC")},
		"credentials around the bad host": {"https://u:SECRET@l\u0130near.app:8443/mcp?key=SECRET", refusal("U+0130")},
		"the xn-- form":                   {"https://xn--bcher-kva.example/mcp", ""},
		"capital letters":                 {"https://MCP.Linear.App/mcp", ""},
		"an IPv6 address and port":        {"http://[::1]:8080/mcp", ""},
		"an IPv4 address":                 {"http://192.168.1.20/mcp", ""},
		"localhost and port":              {"http://localhost:8080/mcp", ""},
		"other letters after the host":    {"https://api.example/b\u00fccher?q=\u0130", ""},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			err := config.ValidateServerFile(path, []byte("url: "+tc.url+"\n"))
			got := ""
			if err != nil {
				got = err.Error()
			}
			if got != tc.want {
				t.Errorf("error = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestEditServerFile_aFileWithSettingsMiniWouldIgnoreIsRefused(t *testing.T) {
	const ignored = "mini reads only the first part of this file; " +
		"start every top-level setting at the beginning of its line, and remove any --- or ... line"
	cases := map[string]struct{ file, want string }{
		"only the first setting indented": {"  command: echo\npermissions: {new_tools: disabled}\n", ignored},
		"a comment, then the first setting indented": {
			"# note\n  command: echo\npermissions: {new_tools: disabled}\n", ignored,
		},
		"settings after ---":          {"command: echo\n---\npermissions: {new_tools: disabled}\n", ignored},
		"settings after ...":          {"command: echo\n...\npermissions: {new_tools: disabled}\n", ignored},
		"settings after an empty ---": {"command: echo\n---\n---\npermissions: {new_tools: disabled}\n", ignored},
		"--- at the start":            {"# note\n---\ncommand: echo\n", ""},
		"--- at the end":              {"command: echo\n---\n# note\n", ""},
		"... at the end":              {"command: echo\n...\n# note\n", ""},
		"every setting indented":      {"  command: echo\n  tool_timeout: 5s\n", ""},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			testutil.WriteFile(t, config.ServerPath(dir, "svc"), tc.file)
			change := config.ServerFileChange{
				Permissions: &config.PermissionsConfig{NewTools: config.PermissionDisabled},
			}

			_, err := config.EditServerFile(dir, "svc", func(*config.ServerConfig) (config.ServerFileChange, error) {
				return change, nil
			})

			if tc.want == "" && err != nil {
				t.Errorf("error = %v, want the file to load and save", err)
			}
			if tc.want != "" &&
				(!errors.Is(err, config.ErrServerFileInvalid) || !strings.HasSuffix(err.Error(), "svc.yaml: "+tc.want)) {
				t.Errorf("error = %v, want it to end with %q", err, tc.want)
			}
		})
	}
}
