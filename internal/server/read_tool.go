package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"time"

	"github.com/getfusi/mini/internal/clock"
	"github.com/getfusi/mini/internal/jq"
	"github.com/getfusi/mini/internal/projection"
	"github.com/getfusi/mini/internal/response"
	"github.com/getfusi/mini/internal/toolresult"
)

const readFilterTimeout = 5 * time.Second

func (s *Server) handleRead(ctx context.Context, raw json.RawMessage) (any, error) {
	key, filter, err := parseReadArgs(raw)
	if err != nil {
		return nil, err
	}
	b, err := s.readStoredResponse(key)
	if err != nil {
		return nil, err
	}
	if filter == "" {
		return s.capStoredResponse(key, b)
	}
	return s.filterStoredResponse(ctx, b, filter)
}

func (s *Server) filterStoredResponse(ctx context.Context, stored []byte, filter string) (any, error) {
	filterCtx, cancel := clock.WithTimeout(ctx, s.clock, readFilterTimeout)
	defer cancel()
	out, err := jq.Eval(filterCtx, stored, filter)
	if err != nil && filterCtx.Err() != nil && ctx.Err() == nil {
		return nil, fmt.Errorf("%w: read filter took longer than %v; use a simpler filter, such as .items[0].body",
			errInvalidParams, readFilterTimeout)
	}
	if err != nil {
		return nil, fmt.Errorf("%w: read filter: %w", errInvalidParams, err)
	}
	return out, nil
}

func (s *Server) readStoredResponse(key string) ([]byte, error) {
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
	value, ok := toolresult.DecodeExactJSON(stored)
	if !ok {
		return string(stored), nil
	}
	capped := projection.Apply(projection.Params{Value: value, Config: nil, Defaults: s.projDefaults})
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

func parseReadArgs(raw json.RawMessage) (key, filter string, err error) {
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
	return strings.TrimSuffix(p.File, ".json"), p.Filter, nil
}
