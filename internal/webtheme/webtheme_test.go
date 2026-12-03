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

func TestSignInScreen_hasAMarkForEveryToneAndEveryWord(t *testing.T) {
	s := SignInScreen()

	for _, tone := range []string{"success", "danger", "neutral"} {
		if s.Marks[tone] == "" {
			t.Errorf("sign_in.json has no %s mark", tone)
		}
	}
	if s.ViewBox == "" || s.Labels.Connected == "" || s.Labels.Failed == "" || s.Connected.Hint == "" ||
		!strings.Contains(s.Connected.Message, "{name}") {
		t.Errorf("sign_in.json lacks a field or Connected.Message lacks {name}: %+v", s)
	}
}
