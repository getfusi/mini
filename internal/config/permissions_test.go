package config

import "testing"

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
