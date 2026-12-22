package config

import (
	"reflect"
	"testing"
)

func TestPermissionsHides(t *testing.T) {
	tests := []struct {
		name     string
		perm     *PermissionsConfig
		toolName string
		want     bool
	}{
		{name: "nil permissions hide nothing", perm: nil, toolName: "anything", want: false},
		{name: "empty permissions hide nothing", perm: &PermissionsConfig{}, toolName: "anything", want: false},
		{
			name:     "listed tool is hidden case-insensitively",
			perm:     &PermissionsConfig{Hidden: []string{"DeleteRepo"}},
			toolName: "deleterepo",
			want:     true,
		},
		{
			name:     "unlisted tool stays visible",
			perm:     &PermissionsConfig{Hidden: []string{"DeleteRepo"}},
			toolName: "getRepo",
			want:     false,
		},
		{
			name:     "under new_tools: hidden a listed tool is visible case-insensitively",
			perm:     &PermissionsConfig{NewTools: NewToolsHidden, Visible: []string{"GetRepo"}},
			toolName: "getrepo",
			want:     false,
		},
		{
			name:     "under new_tools: hidden a tool the server adds later is hidden",
			perm:     &PermissionsConfig{NewTools: NewToolsHidden, Visible: []string{"GetRepo"}},
			toolName: "brand_new",
			want:     true,
		},
		{
			name:     "under new_tools: hidden an empty list hides everything",
			perm:     &PermissionsConfig{NewTools: NewToolsHidden},
			toolName: "anything",
			want:     true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.perm.Hides(tt.toolName); got != tt.want {
				t.Fatalf("Hides(%q) = %t, want %t", tt.toolName, got, tt.want)
			}
		})
	}
}

func TestServerFile_refusesPermissionsTheModeWouldIgnore(t *testing.T) {
	for name, file := range map[string]string{
		"visible without new_tools: hidden": "command: mini\npermissions:\n  visible: [a]\n",
		"hidden under new_tools: hidden":    "command: mini\npermissions:\n  new_tools: hidden\n  hidden: [a]\n",
		"an unknown mode":                   "command: mini\npermissions:\n  new_tools: off\n",
	} {
		t.Run(name, func(t *testing.T) {
			if err := ValidateServerFile("/cfg/servers/svc.yaml", []byte(file)); err == nil {
				t.Errorf("file loaded:\n%s\nwant an invalid permissions error, since it would expose or hide tools "+
					"the other way from what it names", file)
			}
		})
	}
}

func TestPermissionsHidesAtLeast(t *testing.T) {
	hide := func(tools ...string) *PermissionsConfig { return &PermissionsConfig{Hidden: tools} }
	only := func(tools ...string) *PermissionsConfig {
		return &PermissionsConfig{NewTools: NewToolsHidden, Visible: tools}
	}
	tests := []struct {
		name        string
		mini, agent *PermissionsConfig
		want        bool
	}{
		{name: "an agent without limits is covered by anything", mini: nil, agent: nil, want: true},
		{name: "mini hiding more than the agent asks", mini: hide("delete"), agent: nil, want: true},
		{name: "a hidden tool mini shows", mini: nil, agent: hide("delete"), want: false},
		{
			name:  "the same hidden tools in another case",
			mini:  hide("Delete", "write"),
			agent: hide("delete"),
			want:  true,
		},
		{name: "an allow-list that excludes the hidden tool", mini: only("read"), agent: hide("delete"), want: true},
		{
			name:  "an allow-list that includes the hidden tool",
			mini:  only("read", "delete"),
			agent: hide("delete"),
			want:  false,
		},
		{name: "a hide list can't keep an allow-list", mini: hide("delete"), agent: only("read"), want: false},
		{name: "a narrower allow-list", mini: only("read"), agent: only("read", "write"), want: true},
		{name: "a wider allow-list", mini: only("read", "write"), agent: only("read"), want: false},
		{name: "an empty allow-list keeps any allow-list", mini: only(), agent: only("read"), want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.mini.HidesAtLeast(tt.agent); got != tt.want {
				t.Errorf("%+v.HidesAtLeast(%+v) = %t, want %t", tt.mini, tt.agent, got, tt.want)
			}
		})
	}
}

func TestMergeLimits(t *testing.T) {
	hide := func(tools ...string) *PermissionsConfig { return &PermissionsConfig{Hidden: tools} }
	only := func(tools ...string) *PermissionsConfig {
		return &PermissionsConfig{NewTools: NewToolsHidden, Visible: tools}
	}
	tests := []struct {
		name string
		a, b *PermissionsConfig
		want *PermissionsConfig
	}{
		{name: "both nil", a: nil, b: nil, want: nil},
		{name: "nil with a hide list", a: nil, b: hide("x"), want: nil},
		{name: "an allow-list with nil", a: only("x"), b: nil, want: nil},
		{name: "a hide list hiding nothing with an allow-list", a: hide(), b: only("x"), want: nil},
		{name: "two allow-lists union", a: only("a", "b"), b: only("b", "c"), want: only("a", "b", "c")},
		{
			name: "allow-lists dedupe by case, keeping the first",
			a:    only("Read"),
			b:    only("read", "write"),
			want: only("Read", "write"),
		},
		{name: "overlapping hide lists intersect", a: hide("a", "b"), b: hide("b", "c"), want: hide("b")},
		{name: "hide lists intersect by case", a: hide("Delete"), b: hide("delete"), want: hide("Delete")},
		{name: "disjoint hide lists show everything", a: hide("a"), b: hide("b"), want: nil},
		{name: "allow-list then hide list", a: only("a"), b: hide("a", "b"), want: hide("b")},
		{name: "hide list then allow-list", a: hide("a", "b"), b: only("A"), want: hide("b")},
		{name: "an allow-list covering the hide list", a: only("a", "b"), b: hide("a"), want: nil},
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
	tools := []string{"read", "write", "delete"}
	hidesWrite := &PermissionsConfig{Hidden: []string{"write", "retired"}}
	showsRead := &PermissionsConfig{NewTools: NewToolsHidden, Visible: []string{"read", "retired"}}
	cases := map[string]struct {
		before *PermissionsConfig
		update PermissionsUpdate
		want   PermissionsConfig
	}{
		"hiding adds to a hidden list": {
			hidesWrite,
			PermissionsUpdate{Hidden: map[string]bool{"delete": true}},
			PermissionsConfig{Hidden: []string{"write", "retired", "delete"}},
		},
		"showing takes from a hidden list": {
			hidesWrite,
			PermissionsUpdate{Hidden: map[string]bool{"Write": false}},
			PermissionsConfig{Hidden: []string{"retired"}},
		},
		"hiding takes from a visible list": {
			showsRead,
			PermissionsUpdate{Hidden: map[string]bool{"read": true}},
			PermissionsConfig{NewTools: NewToolsHidden, Visible: []string{"retired"}},
		},
		"showing adds to a visible list": {
			showsRead,
			PermissionsUpdate{Hidden: map[string]bool{"delete": false}},
			PermissionsConfig{NewTools: NewToolsHidden, Visible: []string{"read", "retired", "delete"}},
		},
		"hiding new tools lists the tools shown now": {
			hidesWrite,
			PermissionsUpdate{NewTools: NewToolsHidden},
			PermissionsConfig{NewTools: NewToolsHidden, Visible: []string{"read", "delete"}},
		},
		"showing new tools lists the tools hidden now, but for one shown with it": {
			showsRead,
			PermissionsUpdate{NewTools: NewToolsVisible, Hidden: map[string]bool{"write": false}},
			PermissionsConfig{Hidden: []string{"delete"}},
		},
		"the mode a file without permissions already has": {
			nil, PermissionsUpdate{NewTools: NewToolsVisible}, PermissionsConfig{},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			tc.update.ServerTools = tools
			if got := tc.before.Updated(tc.update); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("Updated = %+v, want %+v", got, tc.want)
			}
		})
	}
}
