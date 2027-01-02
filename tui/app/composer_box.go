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
// composer borders. Keep it at 1 cell so left/right spacing stays tight and
// proportional to the border spacing around the prompt row.
func composerInnerPad(boxW int) int {
	if boxW >= 16 {
		return 1
	}
	return 0
}

// composerContentWidth returns the text width available inside the boxed
// composer for a terminal of width columns.
func (m *Model) composerContentWidth(width int) int {
	boxW := maxInt(m.contentWidth(width), 3)
	hPad := composerInnerPad(boxW)
	return maxInt(boxW-2-2*hPad, 1)
}

// composerTextOriginX is the screen column of the first draft rune inside the
// boxed composer: outer gutter + left border + inner pad + "› ".
func (m *Model) composerTextOriginX(width int, boxed bool) int {
	if !boxed {
		return m.layoutPad(width) + 2
	}
	boxW := maxInt(m.contentWidth(width), 3)
	return m.layoutPad(width) + 1 + composerInnerPad(boxW) + 2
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

// composerWindow is shared by drawing and hit testing. Offset counts runes
// (including newlines) hidden above the visible part of the draft.
func composerWindow(draft string, cursor int) (visible []string, row, col, offset int) {
	lines := strings.Split(draft, "\n")
	col = maxInt(cursor, 0)
	for row < len(lines)-1 {
		n := len([]rune(lines[row]))
		if col <= n {
			break
		}
		col -= n + 1
		row++
	}
	col = minInt(col, len([]rune(lines[row])))
	first := maxInt(0, row-composerMaxLines+1)
	for _, line := range lines[:first] {
		offset += len([]rune(line)) + 1
	}
	return lines[first:minInt(first+composerMaxLines, len(lines))], row - first, col, offset
}

func composerLineScrollStart(runes []rune, avail, cursor int) int {
	budget := avail - 1 // reserve the inline caret cell
	start := cursor
	for start > 0 {
		budget -= textutil.Width(string(runes[start-1]))
		if budget < 0 {
			break
		}
		start--
	}
	return start
}

func (m *Model) composerRuneAtX(line string, cursor int, showCursor bool, x, width int, boxed bool) int {
	col := x - m.composerTextOriginX(width, boxed)
	if !showCursor {
		return runeIndexAtDisplayCol(line, col)
	}
	inner := m.contentWidth(width)
	if boxed {
		inner = m.composerContentWidth(width)
	}
	runes := []rune(line)
	start := composerLineScrollStart(runes, inner-2, cursor)
	if col > textutil.Width(string(runes[start:cursor])) {
		col-- // the caret occupies a cell, but isn't part of the draft
	}
	return start + runeIndexAtDisplayCol(string(runes[start:]), col)
}

// renderBoxedComposer draws the rounded prompt box aligned to the outer gutter:
// a top `╭─╮` divider, side `│` borders with breathing room around the 1..4
// content lines, and a clean uninterrupted bottom `╰─╯` rule.
func (m *Model) renderBoxedComposer(th theme.Theme, width int, focused bool, body []string, topCaption ...string) []string {
	outer := m.layoutPad(width)
	boxW := maxInt(m.contentWidth(width), 3)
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
