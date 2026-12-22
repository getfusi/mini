package config

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func disabling(tools ...string) *PermissionsConfig {
	var p PermissionsConfig
	for _, tool := range tools {
		p.Set(tool, PermissionDisabled)
	}
	return &p
}

func only(tools ...string) *PermissionsConfig {
	p := PermissionsConfig{NewTools: PermissionDisabled}
	for _, tool := range tools {
		p.Set(tool, PermissionEnabled)
	}
	return &p
}

func TestPermissionsEnables(t *testing.T) {
	tests := []struct {
		name     string
		perm     *PermissionsConfig
		toolName string
		want     bool
	}{
		{name: "nil permissions disable nothing", perm: nil, toolName: "anything", want: true},
		{name: "empty permissions disable nothing", perm: &PermissionsConfig{}, toolName: "anything", want: true},
		{name: "a disabled tool in another case", perm: disabling("DeleteRepo"), toolName: "deleterepo", want: false},
		{name: "a tool without a line", perm: disabling("DeleteRepo"), toolName: "getRepo", want: true},
		{
			name: "under new_tools: disabled an enabled tool in another case",
			perm: only("GetRepo"), toolName: "getrepo", want: true,
		},
		{
			name: "under new_tools: disabled a tool the server adds later",
			perm: only("GetRepo"), toolName: "brand_new", want: false,
		},
		{name: "under new_tools: disabled without any lines", perm: only(), toolName: "anything", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.perm.Enables(tt.toolName); got != tt.want {
				t.Fatalf("Enables(%q) = %t, want %t", tt.toolName, got, tt.want)
			}
		})
	}
}

func TestServerFile_refusesPermissionsMiniCantApply(t *testing.T) {
	const onlyTwoSettings = "permissions takes only new_tools and tools, not %s; " +
		"to turn a tool off, put NAME: disabled under tools"
	cases := map[string]struct{ file, want string }{
		"approval": {
			"permissions: {tools: {delete_issue: approval}}",
			`tools.delete_issue is "approval"; use enabled or disabled`,
		},
		"a blank value": {
			"permissions: {tools: {delete_issue: }}", `tools.delete_issue is ""; use enabled or disabled`,
		},
		"a new_tools of off": {"permissions: {new_tools: off}", `new_tools is "off"; use enabled or disabled`},
		"one tool in two cases": {
			"permissions: {tools: {delete_issue: enabled, Delete_Issue: disabled}}",
			"both Delete_Issue and delete_issue",
		},
		"a tool outside tools":   {"permissions: {echo: disabled}", fmt.Sprintf(onlyTwoSettings, `"echo"`)},
		"a misspelled new_tools": {"permissions: {new_tool: disabled}", fmt.Sprintf(onlyTwoSettings, `"new_tool"`)},
		"an unknown setting merged into permissions": {
			"permissions: {<<: {hiden: [echo]}, tools: {echo: enabled}}", fmt.Sprintf(onlyTwoSettings, `"hiden"`),
		},
		"permissions merged into the file": {
			"<<: {permissions: {hiden: [echo]}}", fmt.Sprintf(onlyTwoSettings, `"hiden"`),
		},
		"a key that may hold a token": {"permissions: {token:abc}", fmt.Sprintf(onlyTwoSettings, "the key on line 2")},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			err := ValidateServerFile("/cfg/servers/svc.yaml", []byte("command: mini\n"+tc.file+"\n"))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("loading %s = %v, want an error saying %s", tc.file, err, tc.want)
			}
		})
	}
}

func TestPermissionsSameAs(t *testing.T) {
	saved := disabling("Alpha", "beta")
	cases := map[string]struct {
		other *PermissionsConfig
		want  bool
	}{
		"another order and case": {disabling("BETA", "alpha"), true},
		"a line that repeats new_tools": {
			&PermissionsConfig{
				NewTools: "enabled",
				Tools:    map[string]Permission{"Alpha": "disabled", "beta": "disabled", "gamma": "enabled"},
			}, true,
		},
		"a tool less":     {disabling("alpha"), false},
		"a tool more":     {disabling("alpha", "beta", "gamma"), false},
		"other new_tools": {only(), false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got, back := saved.SameAs(tc.other), tc.other.SameAs(saved); got != tc.want || back != tc.want {
				t.Errorf("SameAs(%+v) = %t, and %t the other way round; want %t", tc.other, got, back, tc.want)
			}
		})
	}
}

func TestPermissionsDisablesAtLeast(t *testing.T) {
	tests := []struct {
		name        string
		mini, agent *PermissionsConfig
		want        bool
	}{
		{name: "an agent without limits is covered by anything", mini: nil, agent: nil, want: true},
		{name: "mini disabling more than the agent asks", mini: disabling("delete"), agent: nil, want: true},
		{name: "a disabled tool mini enables", mini: nil, agent: disabling("delete"), want: false},
		{
			name:  "the same disabled tools in another case",
			mini:  disabling("Delete", "write"),
			agent: disabling("delete"),
			want:  true,
		},
		{
			name:  "an allow-list that excludes the disabled tool",
			mini:  only("read"),
			agent: disabling("delete"),
			want:  true,
		},
		{
			name:  "an allow-list that includes the disabled tool",
			mini:  only("read", "delete"),
			agent: disabling("delete"),
			want:  false,
		},
		{
			name:  "a list of disabled tools can't keep an allow-list",
			mini:  disabling("delete"),
			agent: only("read"),
			want:  false,
		},
		{name: "a narrower allow-list", mini: only("read"), agent: only("read", "write"), want: true},
		{name: "a wider allow-list", mini: only("read", "write"), agent: only("read"), want: false},
		{name: "an empty allow-list keeps any allow-list", mini: only(), agent: only("read"), want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.mini.DisablesAtLeast(tt.agent); got != tt.want {
				t.Errorf("%+v.DisablesAtLeast(%+v) = %t, want %t", tt.mini, tt.agent, got, tt.want)
			}
		})
	}
}

func TestMergeLimits(t *testing.T) {
	tests := []struct {
		name string
		a, b *PermissionsConfig
		want *PermissionsConfig
	}{
		{name: "both nil", a: nil, b: nil, want: nil},
		{name: "nil with disabled tools", a: nil, b: disabling("x"), want: nil},
		{name: "an allow-list with nil", a: only("x"), b: nil, want: nil},
		{name: "limits that disable nothing with an allow-list", a: disabling(), b: only("x"), want: nil},
		{name: "two allow-lists union", a: only("a", "b"), b: only("b", "c"), want: only("a", "b", "c")},
		{
			name: "allow-lists dedupe by case, keeping the first",
			a:    only("Read"),
			b:    only("read", "write"),
			want: only("Read", "write"),
		},
		{
			name: "overlapping disabled tools intersect",
			a:    disabling("a", "b"),
			b:    disabling("b", "c"),
			want: disabling("b"),
		},
		{
			name: "disabled tools intersect by case",
			a:    disabling("Delete"),
			b:    disabling("delete"),
			want: disabling("Delete"),
		},
		{name: "disjoint disabled tools enable everything", a: disabling("a"), b: disabling("b"), want: nil},
		{name: "allow-list then disabled tools", a: only("a"), b: disabling("a", "b"), want: disabling("b")},
		{name: "disabled tools then allow-list", a: disabling("a", "b"), b: only("A"), want: disabling("b")},
		{name: "an allow-list covering the disabled tools", a: only("a", "b"), b: disabling("a"), want: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := MergeLimits(tt.a, tt.b); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("MergeLimits(%+v, %+v) = %+v, want %+v", tt.a, tt.b, got, tt.want)
			}
		})
	}
}

func TestPermissionsUpdated(t *testing.T) {
	disablesWrite := disabling("write", "retired")
	enablesRead := only("read", "retired")
	cases := map[string]struct {
		before *PermissionsConfig
		update PermissionsUpdate
		want   PermissionsConfig
	}{
		"a tool without a line gets one": {
			disablesWrite,
			PermissionsUpdate{Tools: map[string]Permission{"delete": "disabled"}},
			*disabling("write", "retired", "delete"),
		},
		"a tool's line changes, whatever case names it": {
			disablesWrite,
			PermissionsUpdate{Tools: map[string]Permission{"Write": "enabled"}},
			PermissionsConfig{Tools: map[string]Permission{"write": "enabled", "retired": "disabled"}},
		},
		"switching new tools off keeps today's tools as they are": {
			disablesWrite,
			PermissionsUpdate{NewTools: "disabled"},
			PermissionsConfig{NewTools: "disabled", Tools: map[string]Permission{
				"read": "enabled", "write": "disabled", "delete": "enabled", "retired": "disabled",
			}},
		},
		"switching new tools on keeps today's tools as they are, but for one set with it": {
			enablesRead,
			PermissionsUpdate{NewTools: "enabled", Tools: map[string]Permission{"write": "enabled"}},
			PermissionsConfig{NewTools: "enabled", Tools: map[string]Permission{
				"read": "enabled", "write": "enabled", "delete": "disabled", "retired": "enabled",
			}},
		},
		"removing the line of a tool the server doesn't list": {
			disablesWrite, PermissionsUpdate{Remove: []string{"Retired"}}, *disabling("write"),
		},
		"removing can't change a tool the server lists": {
			disablesWrite, PermissionsUpdate{Remove: []string{"write"}}, *disablesWrite,
		},
		"the new_tools a file without permissions already has": {
			nil, PermissionsUpdate{NewTools: "enabled"}, PermissionsConfig{},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			tc.update.ServerTools = []string{"read", "write", "delete"}
			if got := tc.before.Updated(tc.update); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("Updated = %+v, want %+v", got, tc.want)
			}
		})
	}
}
