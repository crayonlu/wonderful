package app

import (
	"strings"

	"github.com/crayonlu/wonderful/tui/textutil"
	"github.com/crayonlu/wonderful/tui/theme"
)

// boxedComposerMinWidth is the narrowest width that leaves room for both side
// borders and a usable prompt prefix inside the composer box.
const boxedComposerMinWidth = 8

// composerInnerPad returns the symmetric horizontal padding inside the rounded
// composer borders so prompt text never touches the vertical border glyph.
func composerInnerPad(boxW int) int {
	if boxW >= 20 {
		return 1
	}
	return 0
}

// composerContentWidth returns the text width available inside the boxed
// composer for a terminal of width columns.
func composerContentWidth(width int) int {
	boxW := maxInt(width-2*layoutPad(width), 3)
	hPad := composerInnerPad(boxW)
	return maxInt(boxW-2-2*hPad, 1)
}

// renderBoxedComposer draws the rounded prompt box aligned to the outer gutter:
// a top `╭─╮` divider, side `│` borders with breathing room around the 1..4
// content lines, and a bottom `╰─╯` divider embedding the caption.
func renderBoxedComposer(th theme.Theme, width int, focused bool, model, body []string, topCaption ...string) []string {
	outer := layoutPad(width)
	boxW := maxInt(width-2*outer, 3)
	slot := "border"
	if focused {
		slot = "accent"
	}
	inner := maxInt(boxW-2, 1)
	hPad := composerInnerPad(boxW)
	textW := maxInt(inner-2*hPad, 1)
	padStr := strings.Repeat(" ", hPad)
	outerStr := strings.Repeat(" ", outer)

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
	out := []string{outerStr + top}
	for _, line := range body {
		row := side + padStr + fitStyledLine(textutil.Pad(line, textW), textW) + padStr + side
		out = append(out, outerStr+row)
	}
	out = append(out, outerStr+composerBottomEdge(th, slot, inner, model))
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

// boxedComposerFits reports whether the screen can afford the rounded composer
// box (top edge, at least one content line, bottom edge) together with the
// status line and contextual shortcuts bar.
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
