package app

import (
	"strings"

	"github.com/crayonlu/wonderful/tui/planreview"
	"github.com/crayonlu/wonderful/tui/prompt"
	"github.com/crayonlu/wonderful/tui/rewind"
	"github.com/crayonlu/wonderful/tui/textutil"
	"github.com/crayonlu/wonderful/tui/theme"
)

const (
	modalMaxWidth        = 82
	modalPaletteMaxWidth = 80
	modalHelpMaxWidth    = 104
	modalHelpNarrowMax   = 78
	modalHelpDesktopMin  = 108
	modalPlanMaxWidth    = 96
	selectMarker         = "▌ "
	selectMarkerIdle     = "  "
)

// overlayBounds is a screen-space rectangle recorded for overlay hit-testing.
type overlayBounds struct {
	X, Y, W, H int
}

func (b overlayBounds) contains(x, y int) bool {
	return b.W > 0 && b.H > 0 && x >= b.X && x < b.X+b.W && y >= b.Y && y < b.Y+b.H
}

// modalWidthCapped is the card width for overlays, never exceeding maxW and
// leaving a 2-column gutter on each side of the terminal.
func modalWidthCapped(termWidth, maxW int) int {
	if termWidth < 30 {
		return maxInt(termWidth, 1)
	}
	if maxW < 1 {
		maxW = modalMaxWidth
	}
	return minInt(termWidth-4, maxW)
}

// modalWidth is the default overlay card width (82 columns on desktop).
func modalWidth(termWidth int) int {
	return modalWidthCapped(termWidth, modalMaxWidth)
}

func helpModalMaxWidth(termWidth int) int {
	if termWidth >= modalHelpDesktopMin {
		return modalHelpMaxWidth
	}
	return modalHelpNarrowMax
}

// modalPadding returns the horizontal and vertical inner padding inside a
// modal border, mirroring grok-build's modal_window.rs (generous 2-col / 1-row
// padding on desktop; compact 1-col / 0-row on small terminals).
func modalPadding(width, height int) (hPad, vPad int) {
	if width >= 56 && height >= 14 {
		return 2, 1
	}
	if width >= 36 {
		return 1, 0
	}
	return 0, 0
}

// modalContentWidthCapped returns the text width available inside a modal's
// borders and inner horizontal padding for a given card cap.
func modalContentWidthCapped(width, maxW int) int {
	boxW := modalWidthCapped(width, maxW)
	hPad, _ := modalPadding(width, 24)
	return maxInt(boxW-2-2*hPad, 16)
}

// modalContentWidth returns the text width available inside a default modal.
func modalContentWidth(width int) int {
	return modalContentWidthCapped(width, modalMaxWidth)
}

func helpContentWidth(width int) int {
	return modalContentWidthCapped(width, helpModalMaxWidth(width))
}

// modalAvailHeight caps the overlay so it never overwrites the composer top
// border, and leaves at least 4 rows at the bottom on comfortable screens.
func modalAvailHeight(height, composerTop int) int {
	availH := maxInt(height-1, 0)
	if composerTop > 0 && composerTop < availH {
		availH = composerTop
	}
	if height >= 16 {
		availH = minInt(availH, height-4)
	}
	return availH
}

// frameModal wraps body in a centered rounded-border card with comfortable
// inner padding. On very narrow terminals (< 30 columns) it falls back to
// plain centered lines so no characters are lost to borders.
func frameModal(th theme.Theme, title, slot string, body []string, width, height, composerTop int) []string {
	return frameModalWithMax(th, title, slot, body, width, height, modalMaxWidth, composerTop)
}

// frameModalWithMax is frameModal with an explicit card-width cap.
func frameModalWithMax(th theme.Theme, title, slot string, body []string, width, height, maxW, composerTop int) []string {
	availH := modalAvailHeight(height, composerTop)
	if availH == 0 {
		return nil
	}
	if width < 30 {
		out := make([]string, availH)
		top := maxInt(2, 2+(availH-2-len(body))/2)
		for i, l := range body {
			if top+i < availH {
				out[top+i] = textutil.Truncate(l, width)
			}
		}
		return out
	}
	boxW := modalWidthCapped(width, maxW)
	hPad, vPad := modalPadding(width, height)
	innerW := maxInt(boxW-2-2*hPad, 1)
	padded := padBodyLines(body, innerW)
	if vPad > 0 && len(padded)+2+2*vPad <= availH-2 {
		blank := strings.Repeat(" ", innerW)
		withV := make([]string, 0, len(padded)+2*vPad)
		for range vPad {
			withV = append(withV, blank)
		}
		withV = append(withV, padded...)
		for range vPad {
			withV = append(withV, blank)
		}
		padded = withV
	}
	if hPad > 0 {
		hp := strings.Repeat(" ", hPad)
		for i, l := range padded {
			padded[i] = hp + l + hp
		}
	}
	card := borderStyle(th, slot, title).Width(boxW).
		Render(strings.Join(padded, "\n"))
	cardLines := strings.Split(card, "\n")
	limit := maxInt(availH-2, 1)
	if len(cardLines) > limit {
		if limit >= 2 {
			bottom := cardLines[len(cardLines)-1]
			cardLines = append(append([]string{}, cardLines[:limit-1]...), bottom)
		} else {
			cardLines = cardLines[:limit]
		}
	}
	left := (width - boxW) / 2
	top := maxInt(2, 2+(availH-2-len(cardLines))/2)
	if top+len(cardLines) > availH {
		top = maxInt(0, availH-len(cardLines))
	}
	out := make([]string, availH)
	for i, l := range cardLines {
		if top+i < availH {
			out[top+i] = bgSpaces(th, left) + textutil.Truncate(l, boxW)
		}
	}
	return out
}

func padBodyLines(body []string, innerW int) []string {
	out := make([]string, len(body))
	for i, l := range body {
		out[i] = textutil.Pad(textutil.Truncate(l, innerW), innerW)
	}
	return out
}

// paletteContentWidth returns the text width available inside the rounded
// palette box after borders and horizontal inner padding.
func paletteContentWidth(width int) int {
	if width < 30 {
		return maxInt(width, 1)
	}
	hPad := 1
	if width >= 60 {
		hPad = 2
	}
	return maxInt(modalWidthCapped(width, modalPaletteMaxWidth)-2-2*hPad, 1)
}

// framePaletteBox renders a rounded-border completion box anchored above the
// composer with comfortable inner horizontal padding.
func framePaletteBox(th theme.Theme, title, slot string, body []string, width int) []string {
	if width < 30 {
		return append([]string{textutil.Truncate(title, width)}, body...)
	}
	boxW := modalWidthCapped(width, modalPaletteMaxWidth)
	hPad := 1
	if width >= 60 {
		hPad = 2
	}
	innerW := maxInt(boxW-2-2*hPad, 1)
	padded := padBodyLines(body, innerW)
	hp := strings.Repeat(" ", hPad)
	for i, l := range padded {
		padded[i] = hp + l + hp
	}
	card := borderStyle(th, slot, title).Width(boxW).
		Render(strings.Join(padded, "\n"))
	lines := strings.Split(card, "\n")
	left := (width - boxW) / 2
	for i, l := range lines {
		lines[i] = bgSpaces(th, left) + textutil.Truncate(l, boxW)
	}
	return lines
}

func compactTrailingBlanks(lines []string) []string {
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// styledPermissionBody renders the permission modal body with semantic option
// and command highlighting.
func styledPermissionBody(m prompt.PermissionModalModel, width, height int, th theme.Theme) []string {
	innerW := modalContentWidthCapped(width, modalMaxWidth)
	raw := compactTrailingBlanks(strings.Split(prompt.RenderPermissionModal(m, innerW, height, th), "\n"))
	out := make([]string, 0, len(raw))
	for _, l := range raw {
		trimmed := strings.TrimSpace(l)
		switch {
		case strings.Contains(strings.ToLower(trimmed), "permission required"):
			out = append(out, paint(th, "needs_input", true, l))
		case strings.HasPrefix(trimmed, "command:") || strings.HasPrefix(trimmed, "path:") || strings.HasPrefix(trimmed, "agent says:"):
			out = append(out, paint(th, "accent", false, l))
		case strings.EqualFold(trimmed, "options"):
			out = append(out, paint(th, "muted", false, l))
		case strings.HasPrefix(trimmed, selectMarker) || (len(trimmed) > 2 && trimmed[0] >= '1' && trimmed[0] <= '9' && trimmed[1] == ')'):
			slot := "accent"
			if strings.Contains(strings.ToLower(trimmed), "reject") {
				slot = "danger"
			}
			if strings.HasPrefix(trimmed, selectMarker) {
				out = append(out, paint(th, slot, true, l))
			} else {
				out = append(out, paint(th, "muted", false, l))
			}
		case strings.HasPrefix(trimmed, "note:"):
			out = append(out, paint(th, "muted", false, l))
		default:
			out = append(out, paint(th, "", false, l))
		}
	}
	return appendModalFooter(out, "↑/↓ select · 1-9 quick · Enter allow · Esc reject", innerW, th)
}

func styledAskBody(m prompt.AskModalModel, width, height int, th theme.Theme) []string {
	innerW := modalContentWidthCapped(width, modalMaxWidth)
	raw := compactTrailingBlanks(renderAskModalLines(m, innerW, height))
	out := make([]string, 0, len(raw))
	for i, l := range raw {
		trimmed := strings.TrimSpace(l)
		switch {
		case i == 0 || strings.HasPrefix(trimmed, "Question"):
			out = append(out, paint(th, "needs_input", true, l))
		case strings.HasPrefix(l, selectMarker+"[x] "), strings.HasPrefix(l, selectMarkerIdle+"[x] "),
			strings.HasPrefix(l, selectMarker+"[ ] "), strings.HasPrefix(l, selectMarkerIdle+"[ ] "):
			out = append(out, styleAskOption(th, l[:len(selectMarker)], l[len(selectMarker):len(selectMarker)+4], l[len(selectMarker)+4:]))
		case strings.HasPrefix(l, "[x] "):
			out = append(out, paint(th, "success", true, "[x] ")+paint(th, "", false, l[4:]))
		case strings.HasPrefix(l, "[ ] "):
			out = append(out, paint(th, "muted", false, l))
		case strings.HasPrefix(trimmed, "1-9 select"):
			out = append(out, paint(th, "muted", false, l))
		default:
			out = append(out, paint(th, "", false, l))
		}
	}
	return out
}

// styleAskOption colours the selection marker, checkbox and label of an
// ask_user option line without disturbing its column alignment.
func styleAskOption(th theme.Theme, mark, box, label string) string {
	styledMark := mark
	styledLabel := paint(th, "", false, label)
	if mark == selectMarker {
		styledMark = paint(th, "accent", true, mark)
		styledLabel = paint(th, "accent", true, label)
	}
	styledBox := paint(th, "muted", false, box)
	if box == "[x] " {
		styledBox = paint(th, "success", true, box)
	}
	return styledMark + styledBox + styledLabel
}

func renderAskModalLines(m prompt.AskModalModel, width, height int) []string {
	var lines []string
	if len(m.Questions) == 0 {
		return nil
	}
	q := m.Questions[m.Page]
	head := "Question"
	if q.Header != "" {
		head += " · " + q.Header
	}
	lines = append(lines, head, "", q.Question, "")
	for i, opt := range q.Options {
		mark := selectMarkerIdle
		if i == m.Highlight {
			mark = selectMarker
		}
		checked := "[ ] "
		if m.Checked[m.Page][i] {
			checked = "[x] "
		}
		lines = append(lines, mark+checked+opt.Label)
	}
	if m.Note != "" {
		lines = append(lines, "", "note: "+m.Note)
	}
	lines = append(lines, "", "1-9 select · Enter confirm · Esc cancel")
	for len(lines) < height {
		lines = append(lines, "")
	}
	if len(lines) > height {
		lines = lines[:height]
	}
	for i := range lines {
		lines[i] = textutil.Truncate(lines[i], width)
	}
	return lines
}

func styledPlanBody(m planreview.PlanReviewModalModel, width, height int, th theme.Theme) []string {
	innerW := modalContentWidthCapped(width, modalPlanMaxWidth)
	raw := compactBlankLines(strings.Split(planreview.RenderPlanReview(m, innerW, height+2, th), "\n"))
	out := make([]string, 0, len(raw))
	for i, l := range raw {
		switch {
		case i == 0 || strings.HasPrefix(l, "Plan review — "):
			out = append(out, paint(th, "accent", true, l))
		case strings.HasPrefix(l, selectMarker):
			out = append(out, paint(th, "accent", true, l))
		case strings.HasPrefix(l, "Comment: "):
			out = append(out, paint(th, "accent", false, l))
		case strings.HasPrefix(l, "Tab focus"):
			out = append(out, paint(th, "muted", false, l))
		default:
			out = append(out, styleMarkdownLine(th, l))
		}
	}
	return out
}

func styledRewindBody(s *rewind.UIState, width, height int, th theme.Theme) []string {
	innerW := modalContentWidthCapped(width, modalMaxWidth)
	raw := compactTrailingBlanks(strings.Split(rewind.Render(s, innerW, height, th), "\n"))
	out := make([]string, 0, len(raw))
	for i, l := range raw {
		switch {
		case i == 0 || strings.HasPrefix(l, "Rewind — "):
			out = append(out, paint(th, "accent", true, l))
		case strings.HasPrefix(l, selectMarker):
			out = append(out, paint(th, "accent", true, l))
		case strings.Contains(l, "U undo restore"):
			out = append(out, paint(th, "success", false, l))
		case strings.HasPrefix(l, "↑/↓") || strings.HasPrefix(l, "S scope") || strings.HasPrefix(l, "note:"):
			out = append(out, paint(th, "muted", false, l))
		default:
			out = append(out, paint(th, "", false, l))
		}
	}
	return out
}

func compactBlankLines(lines []string) []string {
	out := make([]string, 0, len(lines))
	blank := false
	for _, l := range lines {
		empty := strings.TrimSpace(l) == ""
		if empty && blank {
			continue
		}
		out = append(out, l)
		blank = empty
	}
	return compactTrailingBlanks(out)
}

func appendModalFooter(lines []string, hint string, width int, th theme.Theme) []string {
	styled := paint(th, "muted", false, textutil.Truncate(hint, width))
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.TrimSpace(lines[i]) != "" {
			if i+1 < len(lines) || strings.TrimSpace(lines[i]) != "" {
				lines = append(lines[:i+1], "", styled)
				return lines
			}
			lines = append(lines[:i+1], styled)
			return lines
		}
	}
	return append(lines, styled)
}
