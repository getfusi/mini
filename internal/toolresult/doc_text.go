package toolresult

import (
	"encoding/json"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/projection"
)

// ResultDocText locates a tools/call result's one long text.
type ResultDocText struct {
	Block int      // -1 for structuredContent, else the content block's index
	Path  []string // inside structuredContent, a JSON text block's parsed text, or empty for all of the block's text
}

// ChooseResultDocTexts returns at most one in structuredContent and one across the content blocks.
func ChooseResultDocTexts(
	raw json.RawMessage,
	cfg *config.ProjectionConfig,
	defaults *projection.Defaults,
) []ResultDocText {
	doc, ok := parseResultDoc(raw)
	if !ok {
		return nil
	}
	units := doc.collectUnits()
	projectAll(units, cfg, defaults)
	var chosen []ResultDocText
	for _, s := range soleLongStrings(units) {
		chosen = append(chosen, ResultDocText{Block: s.unit.block, Path: s.path})
	}
	return chosen
}

func projectWithDocTexts(units []projectUnit, cfg *config.ProjectionConfig, defaults *projection.Defaults) {
	projectAll(units, cfg, defaults)
	for _, s := range soleLongStrings(units) {
		s.unit.docText = &projection.DocText{Path: s.path}
		s.unit.project(
			cfg,
			defaults,
		) // Again, because which string is the only long one depends on what every unit keeps.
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

func soleLongStrings(units []projectUnit) []unitString {
	var chosen, content []unitString
	for i := range units {
		u := &units[i]
		var long []unitString
		for _, path := range u.result.LongStringsOutsideLists {
			long = append(long, unitString{unit: u, path: path})
		}
		if u.kind == unitStructured { // Judged alone, because a client that shows structuredContent drops the text blocks.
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
