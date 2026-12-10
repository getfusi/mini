package server

import (
	"fmt"
	"strings"

	"github.com/getfusi/mini/internal/config"
)

func toolFullName(server, tool string) string { return server + "." + tool }

func validateServerName(name string) error {
	if !config.ValidServerName.MatchString(name) {
		return fmt.Errorf("invalid server name: %q", name)
	}
	return nil
}

// nameKey makes server names case-insensitive wherever the daemon keys by name.
func nameKey(name string) string { return strings.ToLower(name) }
