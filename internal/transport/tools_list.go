package transport

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"
)

const (
	maxTools = 1000
	// A guard against a server whose list never ends.
	maxToolsListPages = 100
)

var (
	ErrTooManyTools     = fmt.Errorf("offers more than %d tools, the most mini supports", maxTools)
	ErrToolListCutShort = errors.New("couldn't get the full tool list")
)

type ToolList struct {
	Tools     []ToolDefinition
	Freshness Freshness
}

// Freshness is how long an upstream says its tool list stays current (MCP 2026-07-28 ttlMs). The
// zero value is unmanaged: the upstream gives no lifetime, so the list stays current until a
// change notification.
type Freshness struct {
	managed bool
	until   time.Time
}

func (f Freshness) Stale(now time.Time) bool {
	return f.managed && !now.Before(f.until)
}

// Expire makes any list stale, even an unmanaged one, until a new list replaces it.
func (Freshness) Expire() Freshness {
	return Freshness{managed: true}
}

func (f Freshness) combine(page Freshness) Freshness {
	switch {
	case !f.managed || !page.managed:
		return Freshness{}
	case page.until.Before(f.until):
		return page
	default:
		return f
	}
}

type toolsListPage struct {
	Tools      []ToolDefinition
	NextCursor string
	freshness  Freshness
}

func decodeToolsListPage(raw json.RawMessage, received time.Time, modernVersion string) (toolsListPage, error) {
	if err := requireCompleteResult(raw, "tools/list"); err != nil {
		return toolsListPage{}, err
	}
	var result ToolsListResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return toolsListPage{}, fmt.Errorf("parse tools/list: %w", err)
	}
	page := toolsListPage{Tools: result.Tools, NextCursor: result.NextCursor}
	if modernVersion != "" {
		page.freshness = Freshness{managed: true, until: received.Add(ttlDuration(result.TTLMs))}
	}
	return page, nil
}

func ttlDuration(raw json.RawMessage) time.Duration {
	var millis int64
	err := json.Unmarshal(raw, &millis)
	// A missing, negative or malformed ttlMs counts as 0 (immediately stale) rather than failing the
	// page, so a bad hint never costs the agent its tools.
	if err != nil || millis < 0 || millis > math.MaxInt64/int64(time.Millisecond) {
		return 0
	}
	return time.Duration(millis) * time.Millisecond
}

func paginateToolsList(
	ctx context.Context,
	callPage func(context.Context, string) (toolsListPage, error),
) (ToolList, error) {
	var toolList ToolList
	cursor := ""
	seen := map[string]bool{}
	for i := range maxToolsListPages {
		page, err := callPage(ctx, cursor)
		if err != nil && i > 0 {
			return ToolList{}, fmt.Errorf("%w: page %d: %w", ErrToolListCutShort, i+1, err)
		}
		if err != nil {
			return ToolList{}, err
		}
		toolList.addPage(i, page)
		if len(toolList.Tools) > maxTools {
			return ToolList{}, ErrTooManyTools
		}
		cursor = page.NextCursor
		if cursor == "" {
			return toolList, nil
		}
		if seen[cursor] {
			// Some servers ignore cursors, so keep the list; ask again next time in case paging only broke briefly.
			toolList.Freshness = toolList.Freshness.Expire()
			return toolList, nil
		}
		seen[cursor] = true
	}
	return ToolList{}, fmt.Errorf("%w: it runs past %d pages", ErrToolListCutShort, maxToolsListPages)
}

func (l *ToolList) addPage(index int, page toolsListPage) {
	l.Tools = append(l.Tools, page.Tools...)
	if index == 0 {
		l.Freshness = page.freshness
		return
	}
	l.Freshness = l.Freshness.combine(page.freshness)
}
