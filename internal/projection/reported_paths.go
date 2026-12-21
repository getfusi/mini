package projection

import (
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/getfusi/mini/internal/jq"
)

type cut struct {
	segments []string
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
		if c := compareSegments(a.segments[i], b.segments[i]); c != 0 {
			return c
		}
	}
	return len(a.segments) - len(b.segments)
}

func compareSegments(a, b string) int {
	ai, aIsIndex := indexOf(a)
	bi, bIsIndex := indexOf(b)
	if aIsIndex && bIsIndex {
		return ai - bi
	}
	return strings.Compare(a, b)
}

func indexOf(segment string) (int, bool) {
	if len(segment) < 3 || segment[0] != '[' || segment[len(segment)-1] != ']' {
		return 0, false
	}
	n, err := strconv.Atoi(segment[1 : len(segment)-1])
	return n, err == nil && n >= 0
}

// A string cut and an array cut never share a group, so each entry reports either chars or items.
func groupCuts(cuts []cut) [][]cut {
	var groups [][]cut
	position := make(map[string]int)
	for _, c := range cuts {
		shape := strconv.FormatBool(c.items > 0) + jq.FormatPath(shapeOf(c.segments))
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

func shapeOf(segments []string) []string {
	shape := slices.Clone(segments)
	for i, seg := range shape {
		if _, isIndex := indexOf(seg); isIndex {
			shape[i] = "[]"
		}
	}
	return shape
}

func collapseGroup(group []cut) []Truncation {
	varying := varyingPositions(group)
	if len(group) == 1 || len(varying) != 1 {
		return individualEntries(group)
	}
	at := make([]int, len(group))
	merged := cut{segments: shapeAt(group[0].segments, varying[0])}
	for i, c := range group {
		at[i], _ = indexOf(c.segments[varying[0]])
		merged.chars += c.chars
		merged.items += c.items
	}
	entry := entryOf(merged)
	entry.At = at
	return []Truncation{entry}
}

func varyingPositions(group []cut) []int {
	var varying []int
	for pos, seg := range group[0].segments {
		if _, isIndex := indexOf(seg); !isIndex {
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
