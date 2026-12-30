package initcmd

import (
	"testing"

	"github.com/getfusi/mini/internal/catalog"
	"github.com/getfusi/mini/internal/config"
)

func TestPlan_InMini_matchesAConfiguredServerByNameOrURL(t *testing.T) {
	plan := Plan{
		written: []config.ServerConfig{{Name: "GitHub"}, {Name: "my-linear", URL: "https://LINEAR.example.com/mcp/"}},
	}
	for _, tt := range []struct {
		entry catalog.Entry
		want  bool
	}{
		{catalog.Entry{Name: "github", URL: "https://github.example.com/mcp"}, true},
		{catalog.Entry{Name: "linear", URL: "https://linear.example.com/mcp"}, true},
		{catalog.Entry{Name: "notion", URL: "https://notion.example.com/mcp"}, false},
	} {
		if got := plan.InMini(tt.entry); got != tt.want {
			t.Errorf("InMini(%s) = %v, want %v", tt.entry.Name, got, tt.want)
		}
	}
}

func TestSameServerURL_comparesTheHostsMiniConnectsTo(t *testing.T) {
	for _, tt := range []struct {
		a, b string
		want bool
	}{
		{"https://b\u00fccher.example:8443/mcp", "https://XN--bcher-kva.example:8443/mcp/", true},
		{"https://mcp.l\u0130near.app/mcp", "https://mcp.linear.app/mcp", false},
		{"https://\u0378.example/mcp", "https://\u0379.example/mcp", false},
		{"http://[::1]:8080/mcp", "http://[::1]:8080/mcp/", true},
		{"http://[::1]:8080/mcp", "http://[::1]:9090/mcp", false},
	} {
		if got := SameServerURL(tt.a, tt.b); got != tt.want {
			t.Errorf("SameServerURL(%q, %q) = %v, want %v", tt.a, tt.b, got, tt.want)
		}
	}
}
