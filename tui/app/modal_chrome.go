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
	modalMaxWidth        = 84
	modalDesktopMaxWidth = 140
	modalDesktopMinTerm  = 120
)

// modalWidth is the card width for overlays. Narrow terminals keep the 84-col
// cap; desktops at or above 120 columns grow up to 140 so model lists and help
// use the extra space without overflowing (issue 0864).
func modalWidth(termWidth int) int {
	capW := modalMaxWidth
	if termWidth >= modalDesktopMinTerm {
		capW = modalDesktopMaxWidth
	}
	if termWidth < 30 {
		return maxInt(termWidth, 1)
	}
	return minInt(termWidth-4, capW)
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

// modalContentWidth returns the text width available inside a modal's borders
// and inner horizontal padding.
func modalContentWidth(width int) int {
	hPad, _ := modalPadding(width, 24)
	return maxInt(modalWidth(width)-2-2*hPad, 16)
}

// frameModal wraps body in a centered rounded-border card with comfortable
// inner padding. On very narrow terminals (< 30 columns) it falls back to
// plain centered lines so no characters are lost to borders.
func frameModal(th theme.Theme, title, slot string, body []string, width, height int) []string {
	availH := maxInt(height-1, 0)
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
	boxW := modalWidth(width)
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
	// Keep the bottom border above the reserved footer row: the card starts
	// at row 2 and overlayModal skips the last screen line.
	limit := maxInt(height-3, 1)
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
	return maxInt(modalWidth(width)-2-2*hPad, 1)
}

// framePaletteBox renders a rounded-border completion box anchored above the
// composer with comfortable inner horizontal padding.
func framePaletteBox(th theme.Theme, title, slot string, body []string, width int) []string {
	if width < 30 {
		return append([]string{textutil.Truncate(title, width)}, body...)
	}
	boxW := modalWidth(width)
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

// styledPermissionBody renders the permission modal body with semantic option
// and command highlighting.
func styledPermissionBody(m prompt.PermissionModalModel, width, height int, th theme.Theme) []string {
	innerW := maxInt(minInt(width-8, modalWidth(width)-2), 16)
	raw := strings.Split(prompt.RenderPermissionModal(m, innerW, height, th), "\n")
	out := make([]string, 0, len(raw))
	for _, l := range raw {
		trimmed := strings.TrimSpace(l)
		switch {
		case strings.Contains(trimmed, "permission required"):
			out = append(out, paint(th, "needs_input", true, l))
		case strings.HasPrefix(trimmed, "command:") || strings.HasPrefix(trimmed, "path:"):
			out = append(out, paint(th, "accent", false, l))
		case strings.HasPrefix(trimmed, "options:"):
			out = append(out, paint(th, "muted", false, l))
		case strings.HasPrefix(trimmed, "› ") || (len(trimmed) > 2 && trimmed[0] >= '1' && trimmed[0] <= '9' && trimmed[1] == ')'):
			slot := "accent"
			if strings.Contains(trimmed, "[reject") {
				slot = "danger"
			}
			if strings.HasPrefix(trimmed, "› ") {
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
	innerW := maxInt(minInt(width-8, modalWidth(width)-2), 16)
	raw := renderAskModalLines(m, innerW, height)
	out := make([]string, 0, len(raw))
	for i, l := range raw {
		switch {
		case i == 0 || strings.HasPrefix(strings.TrimSpace(l), "[ask_user]"):
			out = append(out, paint(th, "needs_input", true, l))
		case strings.HasPrefix(l, "› [x] "), strings.HasPrefix(l, "  [x] "),
			strings.HasPrefix(l, "› [ ] "), strings.HasPrefix(l, "  [ ] "):
			out = append(out, styleAskOption(th, l[:2], l[2:6], l[6:]))
		case strings.HasPrefix(l, "[x] "):
			out = append(out, paint(th, "success", true, "[x] ")+paint(th, "", false, l[4:]))
		case strings.HasPrefix(l, "[ ] "):
			out = append(out, paint(th, "muted", false, l))
		case strings.HasPrefix(l, "1-9 select"):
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
	if mark == "› " {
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
	head := "[ask_user]"
	if q.Header != "" {
		head += " " + q.Header
	}
	lines = append(lines, head, q.Question)
	for i, opt := range q.Options {
		mark := "  "
		if i == m.Highlight {
			mark = "› "
		}
		checked := "[ ] "
		if m.Checked[m.Page][i] {
			checked = "[x] "
		}
		lines = append(lines, mark+checked+opt.Label)
	}
	if m.Note != "" {
		lines = append(lines, "note: "+m.Note)
	}
	lines = append(lines, "1-9 select · Enter confirm · Esc cancel")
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
	innerW := maxInt(minInt(width-8, modalWidth(width)-2), 16)
	// Render with extra height so the pure renderer's footer hint is not
	// truncated, then collapse blank filler lines for a compact card.
	raw := compactBlankLines(strings.Split(planreview.RenderPlanReview(m, innerW, height+2, th), "\n"))
	out := make([]string, 0, len(raw))
	for i, l := range raw {
		switch {
		case i == 0 || strings.HasPrefix(l, "Plan review — "):
			out = append(out, paint(th, "accent", true, l))
		case strings.HasPrefix(l, "▸ "):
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
	innerW := maxInt(minInt(width-8, modalWidth(width)-2), 16)
	raw := strings.Split(rewind.Render(s, innerW, height, th), "\n")
	out := make([]string, 0, len(raw))
	for i, l := range raw {
		switch {
		case i == 0 || strings.HasPrefix(l, "Rewind — "):
			out = append(out, paint(th, "accent", true, l))
		case strings.HasPrefix(l, "▸ "):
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
	return out
}

func appendModalFooter(lines []string, hint string, width int, th theme.Theme) []string {
	styled := paint(th, "muted", false, textutil.Truncate(hint, width))
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.TrimSpace(lines[i]) != "" {
			lines = append(lines[:i+1], styled)
			return lines
		}
	}
	return append(lines, styled)
}
