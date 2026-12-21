package projection

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/getfusi/mini/internal/config"
)

type WholeText struct {
	Path []string // empty for a bare string
}

type WholeTextParams struct {
	Value    any
	Config   *config.ProjectionConfig
	Defaults *Defaults
	At       *WholeText // nil: no string gets the whole-text limit
}

func ApplyWholeTextAt(p WholeTextParams) Result {
	effective := mergeWithDefaults(p.Config, p.Defaults)
	effective.wholeText = p.At
	return apply(p.Value, effective)
}

// ApplyWholeText projects a whole tool result as mini call sees it. A list there is the result's content
// blocks, so its one long text block is the answer; any other list holds data and gets no whole-text target.
func ApplyWholeText(value any, cfg *config.ProjectionConfig, defaults *Defaults) Result {
	return ApplyWholeTextAt(WholeTextParams{
		Value:    value,
		Config:   cfg,
		Defaults: defaults,
		At:       wholeTextOf(value, cfg, defaults),
	})
}

func wholeTextOf(value any, cfg *config.ProjectionConfig, defaults *Defaults) *WholeText {
	if blocks, isList := value.([]any); isList {
		return soleLongBlock(blocks, defaults)
	}
	return Sole(LongStrings(value, cfg, defaults))
}

// LongStrings returns the paths of value's strings longer than the string limit that no array holds and cfg
// keeps. It stops at two, because callers only need to know whether there is exactly one.
func LongStrings(value any, cfg *config.ProjectionConfig, defaults *Defaults) [][]string {
	if !wholeTextOn(defaults) {
		return nil
	}
	f := longStringFinder{limit: defaults.StringLimit}
	f.walk(value, projCtx{cfg: mergeWithDefaults(cfg, defaults)})
	return f.found
}

func Sole(paths [][]string) *WholeText {
	if len(paths) != 1 {
		return nil
	}
	return &WholeText{Path: paths[0]}
}

func wholeTextOn(d *Defaults) bool {
	return d != nil && d.StringLimit > 0 && d.WholeTextLimit > d.StringLimit
}

type longStringFinder struct {
	limit int
	found [][]string
}

func (f *longStringFinder) walk(value any, ctx projCtx) {
	if len(f.found) > 1 {
		return
	}
	switch v := value.(type) {
	case string:
		if len(v) > f.limit && utf8.RuneCountInString(v) > f.limit {
			f.found = append(f.found, ctx.path)
		}
	case map[string]any:
		f.walkFields(v, ctx)
	}
}

func (f *longStringFinder) walkFields(m map[string]any, ctx projCtx) {
	if ctx.pastNestingBound() { // same bound as projectMap, so no string the projection leaves alone is counted
		return
	}
	for k, child := range m {
		if !shouldSkipField(k, ctx) {
			f.walk(child, ctx.child(k, config.ExcludeStep{Field: k}, 1))
		}
	}
}

func soleLongBlock(blocks []any, defaults *Defaults) *WholeText {
	if !wholeTextOn(defaults) {
		return nil
	}
	var longs [][]string
	for i, block := range blocks {
		path, text, ok := blockText(block, i)
		if ok && utf8.RuneCountInString(text) > defaults.StringLimit {
			longs = append(longs, path)
		}
	}
	return Sole(longs)
}

func blockText(block any, index int) (path []string, text string, ok bool) {
	m, isMap := block.(map[string]any)
	if !isMap {
		return nil, "", false
	}
	at := fmt.Sprintf("[%d]", index)
	switch m["type"] {
	case "text":
		text, ok = m["text"].(string)
		path = []string{at, "text"}
	case "resource":
		resource, _ := m["resource"].(map[string]any)
		text, ok = resource["text"].(string)
		path = []string{at, "resource", "text"}
	}
	return path, text, ok && !json.Valid([]byte(strings.TrimSpace(text)))
}
