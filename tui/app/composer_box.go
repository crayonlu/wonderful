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

// composerTextOriginX is the screen column of the first draft rune inside the
// boxed composer: outer gutter + left border + inner pad + "› ".
func composerTextOriginX(width int, boxed bool) int {
	if !boxed {
		return layoutPad(width) + 2
	}
	boxW := maxInt(contentWidth(width), 3)
	return layoutPad(width) + 1 + composerInnerPad(boxW) + 2
}

// runeIndexAtDisplayCol maps a visible display column onto a rune offset,
// treating CJK/wide runes as two cells and snapping to the nearest boundary.
func runeIndexAtDisplayCol(s string, col int) int {
	if col <= 0 {
		return 0
	}
	runes := []rune(s)
	w := 0
	for i, r := range runes {
		cw := textutil.Width(string(r))
		if cw < 1 {
			cw = 1
		}
		if col < w+cw {
			if col-w >= (cw+1)/2 {
				return i + 1
			}
			return i
		}
		w += cw
	}
	return len(runes)
}

// composerLineScrollStart returns the first visible rune of a horizontally
// scrolled composer line, matching composerLineDisplay.
func composerLineScrollStart(line string, avail, cursorCol int, showCursor bool) int {
	runes := []rune(line)
	if cursorCol < 0 {
		cursorCol = 0
	}
	if cursorCol > len(runes) {
		cursorCol = len(runes)
	}
	budget := avail
	if showCursor {
		budget--
		if budget < 0 {
			budget = 0
		}
	}
	start := 0
	if showCursor {
		w := 0
		for i := cursorCol - 1; i >= 0; i-- {
			cw := textutil.Width(string(runes[i]))
			if w+cw > budget {
				break
			}
			w += cw
			start = i
		}
	}
	return start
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
