package app

import (
	"strings"

	"github.com/crayonlu/wonderful/tui/textutil"
	"github.com/crayonlu/wonderful/tui/theme"
)

// boxedComposerMinWidth is the narrowest width that leaves room for both side
// borders and a usable prompt prefix inside the composer box (issue 0854).
const boxedComposerMinWidth = 8

// renderBoxedComposer draws the Grok-style rounded prompt box: a top `╭─╮`
// divider, side `│` borders around the 1..4 content lines, and a bottom `╰─╯`
// divider embedding the model caption. Colours come only from th; Mono themes
// still draw the box characters as plain text.
func renderBoxedComposer(th theme.Theme, width int, focused bool, model, body []string, topCaption ...string) []string {
	slot := "muted"
	if focused {
		slot = "accent"
	}
	inner := maxInt(width-2, 1)
	rule := paint(th, slot, false, strings.Repeat("─", inner))
	side := paint(th, slot, false, "│")
	top := paint(th, slot, false, "╭") + rule + paint(th, slot, false, "╮")
	if len(topCaption) > 0 && strings.TrimSpace(topCaption[0]) != "" && inner >= 3 {
		caption := textutil.Truncate(strings.TrimSpace(topCaption[0]), inner-2)
		label := " " + caption + " "
		fill := maxInt(inner-textutil.Width(label), 0)
		top = paint(th, slot, false, "╭") + paint(th, "needs_input", true, label) +
			paint(th, slot, false, strings.Repeat("─", fill)) + paint(th, slot, false, "╮")
	}
	out := []string{top}
	for _, line := range body {
		fitted := fitStyledLine(line, inner)
		pad := inner - textutil.Width(fitted)
		if pad > 0 {
			fitted += bgSpaces(th, pad)
		}
		out = append(out, side+fitted+side)
	}
	out = append(out, composerBottomEdge(th, slot, inner, model))
	return out
}

// composerBottomEdge renders `╰` + model caption + `─` fill + `╯`, or a plain
// bottom rule when the caption is empty.
func composerBottomEdge(th theme.Theme, slot string, inner int, model []string) string {
	start := paint(th, slot, false, "╰")
	end := paint(th, slot, false, "╯")
	caption := strings.TrimSpace(strings.Join(model, " "))
	if caption == "" || inner < 3 {
		return start + paint(th, slot, false, strings.Repeat("─", inner)) + end
	}
	caption = textutil.Truncate(caption, inner-2)
	label := " " + caption + " "
	fill := maxInt(inner-textutil.Width(label), 0)
	return start + paint(th, "muted", false, label) +
		paint(th, slot, false, strings.Repeat("─", fill)) + end
}

// boxedComposerFits reports whether the session screen can afford the rounded
// composer box (top edge, at least one content line, bottom edge) together with
// the status line and contextual shortcuts bar.
func boxedComposerFits(width, height, chromeRows int) bool {
	if width < boxedComposerMinWidth {
		return false
	}
	reserved := 1 // status line
	if height >= shortcutsMinHeight {
		reserved++ // status line + bottom shortcuts bar
	}
	return height-chromeRows-reserved >= 3
}
