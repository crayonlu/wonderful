package app

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"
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
	if width >= 56 {
		if height >= 14 {
			vPad = 1
		}
		return 2, vPad
	}
	if width >= 36 {
		return 1, 0
	}
	return 0, 0
}

// modalContentWidthCapped returns the text width available inside a modal's
// borders and inner horizontal padding for a given card cap.
func modalContentWidthCapped(width, maxW int) int {
	if width < 30 {
		return maxInt(width, 1)
	}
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

// choiceBody records the visible option range at layout time. Never infer
// actions from glyphs, checkboxes or numbers in user/model-supplied text.
type choiceBody struct {
	lines             []string
	row, first, count int
}

func layoutChoices(header string, details, options []string, note string, selected, room int) choiceBody {
	if room < 1 {
		return choiceBody{}
	}
	var b choiceBody
	if room > len(options) {
		b.lines = append(b.lines, header)
	}
	if room-len(b.lines) <= len(options) {
		note = ""
	}
	space := room - len(b.lines) - len(options)
	if note != "" {
		space--
	}
	if space > 0 && len(details) > 0 {
		if space >= len(details)+2 {
			b.lines = append(b.lines, "")
		}
		b.lines = append(b.lines, details[:minInt(space, len(details))]...)
		if space > len(details) {
			b.lines = append(b.lines, "")
		}
	}
	b.row = len(b.lines)
	b.count = minInt(len(options), room-b.row)
	b.first = clampInt(selected-b.count+1, 0, len(options)-b.count)
	b.lines = append(b.lines, options[b.first:b.first+b.count]...)
	if note != "" {
		b.lines = append(b.lines, note)
	}
	return b
}

func (m *Model) dashboardModalSessionLabel(sid string) string {
	if row, ok := m.state.Roster[sid]; ok && row.Title != "" {
		return oneLineText(row.Title)
	}
	return sid
}

func (m *Model) styledPermissionBody(m2 *prompt.PermissionModalModel, width, room int) choiceBody {
	b := styledPermissionBody(m2, width, room, m.cfg.Theme)
	// Approximate visible detail lines from emitted body height above options.
	rows := b.row
	if rows < 1 {
		rows = 1
	}
	m.permDetailRows = max(rows-1, 1)
	return b
}

func styledPermissionBody(m *prompt.PermissionModalModel, width, room int, th theme.Theme) choiceBody {
	details, options := prompt.PermissionSections(*m, modalContentWidth(width))
	header := oneLineText(details[0])
	details = details[1:]
	if len(details) > 0 && details[0] == "" {
		details = details[1:]
	}
	visible := maxInt(room-1-len(options), 0)
	last := maxInt(len(details)-visible, 0)
	m.ScrollOffset = clampInt(m.ScrollOffset, 0, last)
	if last > 0 {
		header += fmt.Sprintf(" · PgUp/PgDn %d/%d", m.ScrollOffset+1, last+1)
	}
	details = details[m.ScrollOffset:]
	for i, line := range details {
		details[i] = oneLineText(line)
	}
	for i, label := range options {
		slot := "accent"
		if strings.HasPrefix(m.Options[i].Kind, "reject") {
			slot = "danger"
		}
		options[i] = paint(th, slot, i == m.Selected, label)
	}
	return layoutChoices(paint(th, "needs_input", true, header), details, options, "", m.Selected, room)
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

func styledAskBody(m prompt.AskModalModel, width, room int, th theme.Theme) choiceBody {
	if len(m.Questions) == 0 {
		return choiceBody{}
	}
	q := m.Questions[m.Page]
	head := fmt.Sprintf("Question %d/%d", m.Page+1, len(m.Questions))
	if q.Header != "" {
		head += " · " + q.Header
	}
	details := strings.Split(ansi.Hardwrap(q.Question, modalContentWidth(width), true), "\n")
	var options []string
	for i, opt := range q.Options {
		mark := selectMarkerIdle
		if i == m.Highlight {
			mark = selectMarker
		}
		checked := "[ ] "
		if m.Checked[m.Page][i] {
			checked = "[x] "
		}
		line := styleAskOption(th, mark, checked, oneLineText(opt.Label))
		if opt.Description != "" {
			line += paint(th, "muted", false, " · "+oneLineText(opt.Description))
		}
		options = append(options, line)
	}
	if q.AllowCustom {
		mark := selectMarkerIdle
		if m.Highlight == len(q.Options) {
			mark = selectMarker
		}
		label := mark + "Other: " + oneLineText(m.Custom[m.Page])
		if m.CustomActive {
			label += "▏"
		}
		options = append(options, paint(th, "accent", m.CustomActive, label))
	}
	note := ""
	if m.Note != "" {
		note = "note: " + oneLineText(m.Note)
	}
	return layoutChoices(paint(th, "needs_input", true, oneLineText(head)), details, options, note, m.Highlight, room)
}

func styledPlanBody(m *planreview.PlanReviewModalModel, width, room int, th theme.Theme) choiceBody {
	header, preview, options, comment := planreview.ReviewSections(*m, modalContentWidthCapped(width, modalPlanMaxWidth))
	visible := maxInt(1, room-1-len(options))
	m.Scroll = clampInt(m.Scroll, 0, maxInt(0, len(preview)-visible))
	preview = preview[m.Scroll:minInt(len(preview), m.Scroll+visible)]
	for i, line := range preview {
		preview[i] = styleMarkdownLine(th, line)
	}
	if m.Focus == planreview.FocusPlanPrompt && m.Selected >= 0 && m.Selected < len(options) {
		options[m.Selected] = paint(th, "accent", true, options[m.Selected])
	}
	return layoutChoices(paint(th, "accent", true, header), preview, options, paint(th, "accent", false, oneLineText(comment)), m.Selected, room)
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
		case rewindFooterHint(l):
			continue
		case strings.Contains(l, "U undo restore"):
			out = append(out, paint(th, "success", false, l))
		case strings.HasPrefix(l, "note:"):
			out = append(out, paint(th, "muted", false, l))
		default:
			out = append(out, paint(th, "", false, l))
		}
	}
	return out
}

func rewindFooterHint(line string) bool {
	s := strings.TrimSpace(line)
	return strings.HasPrefix(s, "↑/↓") || strings.HasPrefix(s, "S scope") ||
		strings.Contains(s, "Esc back") || strings.Contains(s, "Esc close")
}
