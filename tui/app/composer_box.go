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
// Matches Grok Build CHROME_PAD = 2 on comfortable widths.
func composerInnerPad(boxW int) int {
	switch {
	case boxW >= 24:
		return 2
	case boxW >= 16:
		return 1
	default:
		return 0
	}
}

// composerContentWidth returns the text width available inside the boxed
// composer for a terminal of width columns.
func composerContentWidth(width int) int {
	boxW := maxInt(contentWidth(width), 3)
	hPad := composerInnerPad(boxW)
	return maxInt(boxW-2-2*hPad, 1)
}

// renderBoxedComposer draws the rounded prompt box aligned to the outer gutter:
// a top `╭─╮` divider, side `│` borders with breathing room around the 1..4
// content lines, and a clean uninterrupted bottom `╰─╯` rule.
func renderBoxedComposer(th theme.Theme, width int, focused bool, body []string, topCaption ...string) []string {
	outer := layoutPad(width)
	boxW := maxInt(contentWidth(width), 3)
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
	bottom := paint(th, slot, false, "╰") + rule + paint(th, slot, false, "╯")
	out = append(out, outerStr+bottom)
	return out
}

// boxedComposerFits reports whether the screen can afford the rounded composer
// box (top edge, at least one content line, bottom edge) together with the
// single bottom footer row.
func boxedComposerFits(width, height, chromeRows int) bool {
	if width < boxedComposerMinWidth {
		return false
	}
	return height-chromeRows-1 >= 3
}
