package configtest

import (
	"errors"
	"io/fs"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/testutil"
)

func WriteServer(t testing.TB, dir string, server config.ServerConfig) {
	t.Helper()
	if !config.ValidServerName.MatchString(server.Name) {
		t.Fatalf("invalid server name %q", server.Name)
	}
	data, err := config.EncodeServerFile(server)
	if err != nil {
		t.Fatalf("encode server %s: %v", server.Name, err)
	}
	testutil.WriteFileBytes(t, config.ServerPath(dir, server.Name), data)
}

func writeYAML(t testing.TB, value any) []byte {
	t.Helper()
	data, err := yaml.Marshal(value)
	if err != nil {
		t.Fatalf("marshal YAML: %v", err)
	}
	return data
}

func ServerSaved(t testing.TB, dir, name string) bool {
	t.Helper()
	_, err := config.FindServerFile(dir, name)
	if errors.Is(err, fs.ErrNotExist) {
		return false
	}
	if err != nil {
		t.Fatalf("look for server %s: %v", name, err)
	}
	return true
}
