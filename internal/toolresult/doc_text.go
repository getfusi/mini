package toolresult

import (
	"encoding/json"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/projection"
)

// DocText locates a string of a tools/call result that gets the doc text limit. Block -1 is
// structuredContent; otherwise Path is inside content block Block's text, parsed first when it is JSON,
// or inside its resource text.
type DocText struct {
	Block int
	Path  []string
}

// ChooseDocTexts returns at most one doc text in structuredContent and one in the content blocks.
func ChooseDocTexts(raw json.RawMessage, cfg *config.ProjectionConfig, defaults *projection.Defaults) []DocText {
	doc, ok := parseResultDoc(raw)
	if !ok {
		return nil
	}
	units := doc.collectUnits()
	projectAll(units, cfg, defaults)
	var chosen []DocText
	for _, s := range chooseDocTexts(units) {
		chosen = append(chosen, DocText{Block: s.unit.block, Path: s.path})
	}
	return chosen
}

// projectWithDocTexts projects the units holding a doc text twice, because which string that is
// depends on what every unit keeps.
func projectWithDocTexts(units []projectUnit, cfg *config.ProjectionConfig, defaults *projection.Defaults) {
	projectAll(units, cfg, defaults)
	for _, s := range chooseDocTexts(units) {
		s.unit.docText = &projection.DocText{Path: s.path}
		s.unit.project(cfg, defaults)
	}
}

func projectAll(units []projectUnit, cfg *config.ProjectionConfig, defaults *projection.Defaults) {
	for i := range units {
		units[i].project(cfg, defaults)
	}
}

type unitString struct {
	unit *projectUnit
	path []string
}

// chooseDocTexts judges structuredContent apart from the content blocks, because a client that shows
// structuredContent drops the text blocks.
func chooseDocTexts(units []projectUnit) []unitString {
	var chosen, content []unitString
	for i := range units {
		u := &units[i]
		var long []unitString
		for _, path := range u.result.LongStringsOutsideLists {
			long = append(long, unitString{unit: u, path: path})
		}
		if u.kind == unitStructured {
			chosen = appendSole(chosen, long)
		} else {
			content = append(content, long...)
		}
	}
	return appendSole(chosen, content)
}

func appendSole(chosen, candidates []unitString) []unitString {
	if len(candidates) != 1 {
		return chosen
	}
	return append(chosen, candidates[0])
}
