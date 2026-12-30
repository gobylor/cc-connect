package feishu

import (
	"strings"
	"testing"

	"github.com/chenhg5/cc-connect/core"
)

var _ core.ReplyFooterHighlighter = (*Platform)(nil)

func TestHighlightReplyFooterSurvivesCardRendering(t *testing.T) {
	footer := (&Platform{}).HighlightReplyFooter("5h 91% (03:00)") + " · week 32%"
	card := buildCardJSONWithStatusFooter("answer", footer)
	if !strings.Contains(card, `color='orange'`) && !strings.Contains(card, `color=\u0027orange\u0027`) {
		t.Fatalf("highlight missing from card: %s", card)
	}
	if got, want := footerHighlightStripper.Replace(footer), "5h 91% (03:00) · week 32%"; got != want {
		t.Fatalf("plain footer = %q, want %q", got, want)
	}
}
