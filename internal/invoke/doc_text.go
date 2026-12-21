package invoke

import (
	"encoding/json"
	"fmt"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/projection"
	"github.com/getfusi/mini/internal/toolresult"
	"github.com/getfusi/mini/internal/transport"
)

// docTextIn finds the string proxy mode would give the doc text limit and locates it in what
// ExtractContent returns, so mini call keeps the same string whole.
func docTextIn(raw json.RawMessage, cfg *config.ProjectionConfig, defaults *projection.Defaults) *projection.DocText {
	result, err := checkedResult(raw)
	if err != nil {
		return nil
	}
	form := extractedFormOf(result)
	for _, chosen := range toolresult.ChooseDocTexts(raw, cfg, defaults) {
		if (chosen.Block < 0) == (form == fromStructured) {
			return extractedDocText(result, form, chosen)
		}
	}
	return nil
}

func extractedDocText(
	result transport.ToolCallResult,
	form extractedForm,
	chosen toolresult.DocText,
) *projection.DocText {
	if form != fromContentArray {
		return &projection.DocText{Path: chosen.Path}
	}
	// The content array keeps a JSON text block as one string, so that whole string gets the limit.
	block := fmt.Sprintf("[%d]", chosen.Block)
	if result.Content[chosen.Block].Type == "resource" {
		return &projection.DocText{Path: []string{block, "resource", "text"}}
	}
	return &projection.DocText{Path: []string{block, "text"}}
}
