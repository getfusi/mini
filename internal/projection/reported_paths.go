package projection

import (
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/getfusi/mini/internal/jq"
)

// isIndex says which segments are list positions, because an object key can be spelled like one ("[0]").
type cut struct {
	segments []string
	isIndex  []bool
	chars    int
	items    int
}

func collapseExcluded(paths []string) []string {
	if len(paths) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(paths))
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		wk := jq.CollapseIndex(p)
		if !seen[wk] {
			seen[wk] = true
			out = append(out, wk)
		}
	}
	sort.Strings(out)
	return out
}

func reportCuts(cuts []cut) []Truncation {
	if len(cuts) == 0 {
		return nil
	}
	slices.SortFunc(cuts, compareCuts)
	var out []Truncation
	for _, group := range groupCuts(cuts) {
		out = append(out, collapseGroup(group)...)
	}
	return out
}

func compareCuts(a, b cut) int {
	for i := 0; i < len(a.segments) && i < len(b.segments); i++ {
		if c := compareSegments(a, b, i); c != 0 {
			return c
		}
	}
	return len(a.segments) - len(b.segments)
}

func compareSegments(a, b cut, i int) int {
	if a.isIndex[i] && b.isIndex[i] {
		ai, _ := arrayIndex(a.segments[i])
		bi, _ := arrayIndex(b.segments[i])
		return ai - bi
	}
	if c := strings.Compare(a.segments[i], b.segments[i]); c != 0 {
		return c
	}
	return boolRank(b.isIndex[i]) - boolRank(a.isIndex[i])
}

func boolRank(b bool) int {
	if b {
		return 1
	}
	return 0
}

func arrayIndex(segment string) (int, bool) {
	if len(segment) < 3 || segment[0] != '[' || segment[len(segment)-1] != ']' {
		return 0, false
	}
	n, err := strconv.Atoi(segment[1 : len(segment)-1])
	return n, err == nil && n >= 0
}

func groupCuts(cuts []cut) [][]cut {
	var groups [][]cut
	position := make(map[string]int)
	for _, c := range cuts {
		shape := cutShape(c)
		i, seen := position[shape]
		if !seen {
			i = len(groups)
			position[shape] = i
			groups = append(groups, nil)
		}
		groups[i] = append(groups[i], c)
	}
	return groups
}

func cutShape(c cut) string {
	var b strings.Builder
	b.WriteString(cutKind(c))
	for i, seg := range c.segments {
		if c.isIndex[i] {
			b.WriteString("|[]")
			continue
		}
		b.WriteString("|k" + strconv.Itoa(len(seg)) + ":" + seg)
	}
	return b.String()
}

func cutKind(c cut) string {
	if c.items > 0 {
		return "items"
	}
	return "chars"
}

func collapseGroup(group []cut) []Truncation {
	varying := varyingPositions(group)
	if len(group) == 1 || len(varying) != 1 {
		return individualEntries(group)
	}
	at := make([]int, len(group))
	merged := cut{segments: shapeAt(group[0].segments, varying[0])}
	for i, c := range group {
		at[i], _ = arrayIndex(c.segments[varying[0]])
		merged.chars += c.chars
		merged.items += c.items
	}
	entry := entryOf(merged)
	entry.Indexes = at
	return []Truncation{entry}
}

func varyingPositions(group []cut) []int {
	var varying []int
	for pos, seg := range group[0].segments {
		if !group[0].isIndex[pos] {
			continue
		}
		if slices.ContainsFunc(group[1:], func(c cut) bool { return c.segments[pos] != seg }) {
			varying = append(varying, pos)
		}
	}
	return varying
}

func shapeAt(segments []string, position int) []string {
	out := slices.Clone(segments)
	out[position] = "[]"
	return out
}

func individualEntries(group []cut) []Truncation {
	out := make([]Truncation, len(group))
	for i, c := range group {
		out[i] = entryOf(c)
	}
	return out
}

func entryOf(c cut) Truncation {
	return Truncation{JQPath: jq.FormatPath(c.segments), Chars: c.chars, Items: c.items}
}
