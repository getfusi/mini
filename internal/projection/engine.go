package projection

import (
	"fmt"
	"slices"
	"unicode/utf8"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/jq"
)

type Truncation struct {
	JQPath  string `json:"path"` // e.g. .files[3].patch
	Indexes []int  `json:"at,omitempty"`
	Chars   int    `json:"chars,omitempty"`
	Items   int    `json:"items,omitempty"`
}

type Result struct {
	Summary      any
	ExcludedKeys []string
	Truncated    []Truncation
	// LongStringsOutsideLists holds the paths of at most two kept strings longer than the default text limit
	// that no list holds, when the doc text limit is on: a result's doc text is the only one there is.
	LongStringsOutsideLists [][]string
}

// Deeper values are left as they are, uncut: each level copies its path, so projecting them would cost the square
// of the depth.
const maxProjectedNesting = 128

// Agents read a text that just stops as complete, even with a notice elsewhere in the result, and then tell the user
// that what was cut doesn't exist.
const cutMarkFormat = " [mini cut the remaining %d characters]"

type projCtx struct {
	cfg         *effectiveConfig
	fieldDepth  int
	inList      bool
	path        []string
	isIndex     []bool
	steps       []config.ExcludeStep
	excluded    *[]string
	truncated   *[]cut
	longStrings *[][]string
}

func (c projCtx) child(segment string, step config.ExcludeStep, fieldDepthDelta int) projCtx {
	child := projCtx{
		cfg:         c.cfg,
		fieldDepth:  c.fieldDepth + fieldDepthDelta,
		inList:      c.inList || step.Array,
		path:        append(slices.Clone(c.path), segment),
		isIndex:     append(slices.Clone(c.isIndex), step.Array),
		excluded:    c.excluded,
		truncated:   c.truncated,
		longStrings: c.longStrings,
	}
	if len(c.cfg.exclude) > 0 {
		child.steps = append(slices.Clone(c.steps), step)
	}
	return child
}

func (c projCtx) pastNestingBound() bool { return len(c.path) >= maxProjectedNesting }

// Params is what Apply projects: Value under Config, with Defaults for whatever Config leaves unset.
type Params struct {
	Value    any
	Config   *config.ProjectionConfig
	Defaults *Defaults
	DocText  *DocText
}

func Apply(p Params) Result {
	effective := mergeWithDefaults(p.Config, p.Defaults)
	effective.docText = p.DocText
	var excluded []string
	var truncated []cut
	var longStrings [][]string
	ctx := projCtx{cfg: effective, excluded: &excluded, truncated: &truncated, longStrings: &longStrings}
	summary := project(p.Value, ctx)
	slices.Sort(excluded)
	return Result{
		Summary:                 summary,
		ExcludedKeys:            collapseExcluded(excluded),
		Truncated:               reportCuts(truncated),
		LongStringsOutsideLists: longStrings,
	}
}

func project(value any, ctx projCtx) any {
	switch v := value.(type) {
	case map[string]any:
		return projectMap(v, ctx)
	case []any:
		return projectArray(v, ctx)
	case string:
		return projectString(v, ctx, "")
	default:
		return value
	}
}

func projectMap(m map[string]any, ctx projCtx) map[string]any {
	if ctx.pastNestingBound() {
		return m
	}
	out := make(map[string]any)
	for k, v := range m {
		if shouldSkipField(k, ctx) {
			*ctx.excluded = append(*ctx.excluded, jq.FormatPath(append(slices.Clone(ctx.path), k)))
			continue
		}
		out[k] = projectMapValue(v, ctx, k)
	}
	return out
}

func shouldSkipField(key string, ctx projCtx) bool {
	if isExcluded(key, ctx.steps, ctx.cfg.exclude) {
		return true
	}
	return ctx.fieldDepth == 0 && len(ctx.cfg.includeOnly) > 0 && !isIncluded(key, ctx.cfg.includeOnly)
}

func projectMapValue(value any, ctx projCtx, fieldName string) any {
	step := config.ExcludeStep{Field: fieldName}
	switch sv := value.(type) {
	case string:
		return projectString(sv, ctx.child(fieldName, step, 0), fieldName)
	case map[string]any:
		return project(sv, ctx.child(fieldName, step, 1))
	case []any:
		return projectNamedArray(sv, ctx.child(fieldName, step, 1), fieldName)
	default:
		return value
	}
}

func projectArray(arr []any, ctx projCtx) []any {
	return projectNamedArray(arr, ctx, "")
}

func projectNamedArray(arr []any, ctx projCtx, fieldName string) []any {
	if ctx.pastNestingBound() {
		return arr
	}
	arr, original := truncateArray(arr, ctx.cfg.listLimitFor(fieldName))
	out := make([]any, len(arr))
	for i, v := range arr {
		out[i] = project(v, ctx.child(fmt.Sprintf("[%d]", i), config.ExcludeStep{Array: true}, 0))
	}
	if len(arr) < original {
		*ctx.truncated = append(
			*ctx.truncated,
			cut{segments: ctx.path, isIndex: ctx.isIndex, items: original - len(arr)},
		)
	}
	return out
}

func truncateArray(arr []any, limit int) ([]any, int) {
	original := len(arr)
	if limit > 0 && len(arr) > limit {
		arr = arr[:limit]
	}
	return arr, original
}

func projectString(s string, ctx projCtx, fieldName string) string {
	if ctx.cfg.stripContent ||
		(ctx.cfg.autoStripThreshold > 0 && len(s) >= ctx.cfg.autoStripThreshold && ctx.cfg.contentFieldSet[fieldName]) {
		s = StripMarkup(s)
	}
	limit := ctx.cfg.textLimitFor(fieldName, ctx.path)
	if limit <= 0 && !ctx.cfg.docTextOn() {
		return s
	}
	runeCount := utf8.RuneCountInString(s)
	ctx.noteLongString(runeCount)
	if limit <= 0 || runeCount <= limit {
		return s
	}
	kept := truncateAtBoundary(s, limit)
	missing := runeCount - utf8.RuneCountInString(kept)
	mark := fmt.Sprintf(cutMarkFormat, missing)
	if missing <= len(mark) { // Cutting would make the text longer, which can also break its schema's maxLength.
		return s
	}
	*ctx.truncated = append(*ctx.truncated, cut{segments: ctx.path, isIndex: ctx.isIndex, chars: missing})
	return kept + mark
}

func isIncluded(key string, includeOnly []string) bool { return slices.Contains(includeOnly, key) }

func isExcluded(key string, parent []config.ExcludeStep, exclude [][]config.ExcludeStep) bool {
	field := config.ExcludeStep{Field: key}
	for _, rule := range exclude {
		if len(rule) == len(parent)+1 && rule[len(parent)] == field && slices.Equal(parent, rule[:len(parent)]) {
			return true
		}
	}
	return false
}

// Boundary searches use ASCII bytes ('.', '\n', ' ') which never appear as
// UTF-8 continuation bytes, so cuts always land on rune boundaries.
func truncateAtBoundary(s string, runeLimit int) string {
	byteLimit := runeOffset(s, runeLimit)
	if byteLimit >= len(s) {
		return s
	}
	if sentenceCut := scanBackward(backwardScanParams{
		text: s, limit: byteLimit, window: 100,
		match: func(b byte) bool { return b == '.' || b == '\n' },
	}); sentenceCut >= 0 {
		return s[:sentenceCut+1]
	}
	if wordCut := scanBackward(backwardScanParams{
		text: s, limit: byteLimit, window: 50, match: func(b byte) bool { return b == ' ' },
	}); wordCut >= 0 {
		return s[:wordCut]
	}
	return s[:byteLimit]
}

func runeOffset(s string, n int) int {
	i := 0
	for range n {
		_, size := utf8.DecodeRuneInString(s[i:])
		i += size
		if i >= len(s) {
			return len(s)
		}
	}
	return i
}

type backwardScanParams struct {
	text   string
	limit  int
	window int
	match  func(byte) bool
}

func scanBackward(p backwardScanParams) int {
	for i := p.limit; i > p.limit-p.window && i > 0; i-- {
		if p.match(p.text[i]) {
			return i
		}
	}
	return -1
}
