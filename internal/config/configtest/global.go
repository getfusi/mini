package configtest

import (
	"path/filepath"
	"testing"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/testutil"
)

func WriteConfig(t testing.TB, dir string, cfg *config.Config) {
	t.Helper()
	testutil.WriteFileBytes(t, filepath.Join(dir, "config.yaml"), writeYAML(t, cfg))
}
