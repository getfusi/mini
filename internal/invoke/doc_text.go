package invoke

import (
	"encoding/json"
	"fmt"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/projection"
	"github.com/getfusi/mini/internal/toolresult"
	"github.com/getfusi/mini/internal/transport"
)

func docTextIn(raw json.RawMessage, cfg *config.ProjectionConfig, defaults *projection.Defaults) *projection.DocText {
	result, err := checkedResult(raw)
	if err != nil {
		return nil
	}
	form := extractedFormOf(result)
	for _, chosen := range toolresult.ChooseResultDocTexts(raw, cfg, defaults) {
		if (chosen.Block < 0) == (form == fromStructured) {
			return extractedDocText(result, form, chosen)
		}
	}
	return nil
}

func extractedDocText(
	result transport.ToolCallResult,
	form extractedForm,
	chosen toolresult.ResultDocText,
) *projection.DocText {
	if form != fromContentArray {
		return &projection.DocText{Path: chosen.Path}
	}
	if len(chosen.Path) > 0 { // A field inside a JSON text block, which the content array keeps as one unparsed string.
		return nil
	}
	block := fmt.Sprintf("[%d]", chosen.Block)
	if result.Content[chosen.Block].Type == "resource" {
		return &projection.DocText{Path: []string{block, "resource", "text"}}
	}
	return &projection.DocText{Path: []string{block, "text"}}
}
