package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/getfusi/mini/internal/jq"
	"github.com/getfusi/mini/internal/projection"
	"github.com/getfusi/mini/internal/response"
)

func (s *Server) handleRead(ctx context.Context, raw json.RawMessage) (any, error) {
	file, filter, err := parseReadArgs(raw)
	if err != nil {
		return nil, err
	}
	file = s.resolveReadPath(file)
	if validationErr := s.validateStorePath(file); validationErr != nil {
		return nil, validationErr
	}
	b, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%w: response file not found; call the tool again", errInvalidParams)
	}
	if err != nil {
		return nil, fmt.Errorf("%w: response file unreadable; call the tool again", errInvalidParams)
	}
	if filter == "" {
		return s.capStoredResponse(strings.TrimSuffix(filepath.Base(file), ".json"), b)
	}
	out, err := jq.Eval(ctx, b, filter)
	if err != nil {
		return nil, fmt.Errorf("%w: read filter: %w", errInvalidParams, err)
	}
	return out, nil
}

// capStoredResponse gives a read without a filter a normal-sized answer whose notice paths read back each cut value.
func (s *Server) capStoredResponse(key string, stored []byte) (any, error) {
	value, ok := decodeStored(stored)
	if !ok {
		return string(stored), nil
	}
	capped := projection.Apply(value, nil, s.projDefaults)
	if len(capped.Truncated) == 0 && len(capped.ExcludedKeys) == 0 {
		return string(stored), nil
	}
	notice := response.ProjectionMeta{
		Msg: response.ProxyMsg, File: key, Excluded: capped.ExcludedKeys, Truncated: capped.Truncated,
	}
	out, err := json.Marshal(withNotice(capped.Summary, notice))
	if err != nil {
		return nil, fmt.Errorf("encode capped response: %w", err)
	}
	return string(out), nil
}

func decodeStored(stored []byte) (any, bool) {
	var value any
	return value, json.Unmarshal(stored, &value) == nil
}

func withNotice(summary any, notice response.ProjectionMeta) any {
	switch v := summary.(type) {
	case map[string]any:
		v["__mini"] = notice
		return v
	case []any:
		return append(v, map[string]any{"__mini": notice})
	}
	return map[string]any{"data": summary, "__mini": notice}
}

func (s *Server) resolveReadPath(file string) string {
	if filepath.Ext(file) == "" {
		file = file + ".json"
	}
	return filepath.Join(s.store.Dir(), file)
}

func parseReadArgs(raw json.RawMessage) (file, filter string, err error) {
	var p struct {
		File   string `json:"file"`
		Filter string `json:"filter"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return "", "", fmt.Errorf("%w: read: %w", errInvalidParams, err)
	}
	if p.File == "" {
		return "", "", fmt.Errorf("%w: read: file is required", errInvalidParams)
	}
	return p.File, p.Filter, nil
}

func (s *Server) validateStorePath(path string) error {
	return validateStorePathWith(validateStorePathParams{
		StoreDir: s.store.Dir(),
		Path:     path,
		Resolve:  resolveSymlinks,
	})
}

type validateStorePathParams struct {
	StoreDir string
	Path     string
	Resolve  func(string) (string, error)
}

func validateStorePathWith(p validateStorePathParams) error {
	// Both sides resolved: a symlink in the store must not escape it, and macOS's TempDir is itself a symlink.
	storeDir, err := p.Resolve(p.StoreDir)
	if err != nil {
		return fmt.Errorf("%w: read: resolve response directory: %w", errInvalidParams, err)
	}
	abs, err := p.Resolve(p.Path)
	if err != nil {
		return fmt.Errorf("%w: read: resolve response path: %w", errInvalidParams, err)
	}
	if !strings.HasPrefix(abs, storeDir+string(filepath.Separator)) {
		return fmt.Errorf("%w: read: path must be within mini response directory", errInvalidParams)
	}
	return nil
}

func resolveSymlinks(path string) (string, error) {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved, nil
	}
	// A missing file resolves through its directory, so an expired response reads as not found, not outside the store.
	if dir, err := filepath.EvalSymlinks(filepath.Dir(path)); err == nil {
		return filepath.Join(dir, filepath.Base(path)), nil
	}
	return filepath.Abs(path)
}
