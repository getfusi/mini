package webtheme

import (
	"strings"
	"testing"
)

func TestInlineCSS_embedsTheFontInsteadOfLinkingIt(t *testing.T) {
	css := InlineCSS()

	if strings.Contains(css, fontURL) || !strings.Contains(css, `url("data:font/woff2;base64,d09GMg`) {
		t.Errorf("InlineCSS still links the font or lacks the woff2 data URL; starts %.200q", css)
	}
	if !strings.Contains(css, "--primary: #5B2BD9") {
		t.Error("InlineCSS lost the theme's tokens")
	}
}
