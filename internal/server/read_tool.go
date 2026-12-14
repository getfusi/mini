package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"

	"github.com/getfusi/mini/internal/jq"
	"github.com/getfusi/mini/internal/projection"
	"github.com/getfusi/mini/internal/response"
)

func (s *Server) handleRead(ctx context.Context, raw json.RawMessage) (any, error) {
	key, filter, err := parseReadArgs(raw)
	if err != nil {
		return nil, err
	}
	b, err := s.readStored(key)
	if err != nil {
		return nil, err
	}
	if filter == "" {
		return s.capStoredResponse(strings.TrimSuffix(key, ".json"), b)
	}
	out, err := jq.Eval(ctx, b, filter)
	if err != nil {
		return nil, fmt.Errorf("%w: read filter: %w", errInvalidParams, err)
	}
	return out, nil
}

func (s *Server) readStored(key string) ([]byte, error) {
	b, err := s.store.ReadRaw(key)
	switch {
	case err == nil:
		return b, nil
	case errors.Is(err, response.ErrInvalidKey), errors.Is(err, response.ErrOutsideStore):
		return nil, fmt.Errorf("%w: read: %w", errInvalidParams, err)
	case errors.Is(err, fs.ErrNotExist):
		return nil, fmt.Errorf("%w: response file not found; call the tool again", errInvalidParams)
	default:
		return nil, fmt.Errorf("%w: response file unreadable; call the tool again", errInvalidParams)
	}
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
	dec := json.NewDecoder(bytes.NewReader(stored))
	dec.UseNumber()
	var value any
	if err := dec.Decode(&value); err != nil {
		return nil, false
	}
	_, err := dec.Token()
	return value, err == io.EOF
}

func withNotice(summary any, notice response.ProjectionMeta) any {
	switch v := summary.(type) {
	case map[string]any:
		if _, hasMini := v["__mini"]; !hasMini {
			v["__mini"] = notice
			return v
		}
	case []any:
		return append(v, map[string]any{"__mini": notice})
	}
	return map[string]any{"data": summary, "__mini": notice}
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
