package app

import (
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/crayonlu/wonderful/tui/reducer"
	"github.com/crayonlu/wonderful/tui/textutil"
	"github.com/crayonlu/wonderful/tui/theme"
)

// spinnerFrames is the braille spinner sequence used for working indicators.
var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

func spinnerFrame(frame int) string {
	if frame < 0 {
		frame = 0
	}
	return spinnerFrames[frame%len(spinnerFrames)]
}

// isMono reports whether colour/SGR output is disabled.
func isMono(th theme.Theme) bool {
	return th.IsMono()
}

// paint renders text through lipgloss using only the theme's semantic slots.
func paint(th theme.Theme, slot string, bold bool, s string) string {
	if s == "" || isMono(th) {
		return s
	}
	st := th.Style(slot)
	if bold {
		st = st.Bold(true)
	}
	return st.Render(s)
}

// bgSpaces returns n visible columns of spaces on the terminal's native canvas.
func bgSpaces(_ theme.Theme, n int) string {
	return strings.Repeat(" ", maxInt(n, 0))
}

// borderStyle returns a lipgloss rounded border style coloured by the theme.
func borderStyle(th theme.Theme, slot, title string) lipgloss.Style {
	_ = title
	st := lipgloss.NewStyle().Border(lipgloss.RoundedBorder())
	if !isMono(th) {
		if c := semanticColor(th, slot); c != "" {
			st = st.BorderForeground(lipgloss.Color(c))
		}
	}
	return st
}

func semanticColor(th theme.Theme, slot string) string {
	switch slot {
	case "border":
		return th.Border
	case "muted":
		if th.Muted != "" {
			return th.Muted
		}
		return th.Border
	case "accent":
		return th.Accent
	case "working":
		return th.Working
	case "needs_input":
		return th.NeedsInput
	case "success":
		return th.Success
	case "danger":
		return th.Danger
	default:
		return th.FG
	}
}

// joinLeftRight places left and right on one line of exactly width columns,
// truncating left first while keeping ANSI escape sequences balanced.
func joinLeftRight(left, right string, width int) string {
	if width < 1 {
		width = 1
	}
	rw := textutil.Width(right)
	if rw >= width {
		return textutil.Truncate(right, width)
	}
	avail := width - rw - 1
	if avail < 1 {
		return textutil.Truncate(left, width)
	}
	l := textutil.Truncate(left, avail)
	gap := width - textutil.Width(l) - rw
	if gap < 0 {
		gap = 0
	}
	return l + strings.Repeat(" ", gap) + right
}

func joinLeftRightBg(_ theme.Theme, left, right string, width int) string {
	return joinLeftRight(left, right, width)
}

// centerLine centers s within width visible columns on the terminal canvas.
func centerLine(th theme.Theme, slot string, bold bool, s string, width int) string {
	return centerStyledLine(th, paint(th, slot, bold, s), width)
}

// centerStyledLine centers an already-styled string on the terminal canvas.
func centerStyledLine(_ theme.Theme, styled string, width int) string {
	if width < 1 {
		width = 1
	}
	w := textutil.Width(styled)
	if w >= width {
		return textutil.Truncate(styled, width)
	}
	left := (width - w) / 2
	return strings.Repeat(" ", left) + styled + strings.Repeat(" ", width-w-left)
}

const maxCanvasWidth = 128

func defaultLayoutPad(width int) int {
	switch {
	case width > 132:
		return (width - maxCanvasWidth) / 2
	case width >= 120:
		return 2
	case width >= 50:
		return 1
	default:
		return 0
	}
}

// layoutPad returns the left outer gutter for the current model's configured
// ui.outer_hpad and ui.max_content_width. When ui.outer_hpad is explicitly set
// without ui.max_content_width, content fills the terminal inside that gutter.
func (m *Model) layoutPad(width int) int {
	return m.layoutGeometry(width).pad
}

func (m *Model) contentWidth(width int) int {
	return m.layoutGeometry(width).inner
}

type layoutGeom struct{ pad, inner int }

func (m *Model) layoutGeometry(width int) layoutGeom {
	if width < 1 {
		return layoutGeom{pad: 0, inner: 1}
	}
	autoPad := defaultLayoutPad(width)
	pad := autoPad
	if m.outerHPad >= 0 {
		pad = min(m.outerHPad, maxInt((width-4)/2, 0))
	}
	inner := maxInt(width-2*pad, 1)
	maxW := m.maxContentWidth
	applyDefaultCap := true
	if m.outerHPad >= 0 && !m.maxContentWidthExplicit {
		applyDefaultCap = false
	}
	if maxW <= 0 {
		applyDefaultCap = false
	}
	if applyDefaultCap && maxW > 0 && inner > maxW {
		inner = maxW
	}
	pad = maxInt(pad, (width-inner)/2)
	return layoutGeom{pad: pad, inner: inner}
}

// transcriptWrapWidth is the prose wrap width used by the session viewport.
func (m *Model) transcriptWrapWidth(width int) int {
	return m.contentWidth(width)
}

// insetLine indents s by pad leading spaces and fits it within width columns.
func insetLine(s string, pad, width int) string {
	if pad <= 0 {
		return textutil.Truncate(s, width)
	}
	avail := maxInt(width-pad, 1)
	return strings.Repeat(" ", pad) + textutil.Truncate(s, avail)
}

// headerLines renders the two-line themed header aligned to the outer gutter:
// bold accent title with semantic status chips, followed by a subtle rule with
// an optional pill.
func (m *Model) headerLines(th theme.Theme, title string, counts map[string]int, width int, pill string) []string {
	pad := m.layoutPad(width)
	inner := m.contentWidth(width)
	titlePart := paint(th, "accent", true, "◆ "+title)
	var chips []string
	if counts["needs_input"] > 0 {
		chips = append(chips, paint(th, "needs_input", false, "● "+strconv.Itoa(counts["needs_input"])+" awaiting"))
	}
	if counts["working"] > 0 {
		chips = append(chips, paint(th, "working", false, "⠋ "+strconv.Itoa(counts["working"])+" working"))
	}
	if counts["idle"] > 0 {
		chips = append(chips, paint(th, "muted", false, "○ "+strconv.Itoa(counts["idle"])+" idle"))
	}
	right := strings.Join(chips, paint(th, "muted", false, " · "))
	line0 := insetLine(joinLeftRight(titlePart, right, inner), pad, width)
	line1 := insetLine(horizontalRule(th, inner, pill), pad, width)
	return []string{line0, line1}
}

// quietSessionHeaderCounts drops the noisy idle chip when the roster is a
// single idle session. Working, awaiting, or two-or-more sessions keep chips.
func quietSessionHeaderCounts(counts map[string]int) map[string]int {
	total := 0
	for _, n := range counts {
		total += n
	}
	if counts["working"] == 0 && counts["needs_input"] == 0 && total <= 1 {
		return map[string]int{}
	}
	return counts
}

// horizontalRule renders a subtle ─ rule with an optional right-aligned pill.
func horizontalRule(th theme.Theme, width int, pill string) string {
	if width < 1 {
		width = 1
	}
	if pill == "" {
		return paint(th, "border", false, strings.Repeat("─", width))
	}
	label := " " + pill + " "
	pw := textutil.Width(label)
	if pw >= width {
		return textutil.Truncate(paint(th, "needs_input", true, label), width)
	}
	base := paint(th, "border", false, strings.Repeat("─", width-pw))
	return base + paint(th, "needs_input", true, label)
}

// activityBadge renders the semantic activity indicator for a session row.
func activityBadge(th theme.Theme, activity, frame string) string {
	switch activity {
	case "needs_input":
		return paint(th, "needs_input", true, "● needs input")
	case "working":
		return paint(th, "working", true, frame+" working")
	case "idle":
		return paint(th, "muted", false, "○ idle")
	case "completed":
		return paint(th, "success", false, "✓ completed")
	case "failed":
		return paint(th, "danger", false, "✗ failed")
	case "inactive":
		return paint(th, "muted", false, "○ inactive")
	default:
		if activity == "" {
			activity = "idle"
		}
		return paint(th, "muted", false, "○ "+strings.ReplaceAll(activity, "_", " "))
	}
}

func oneLineText(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r", " "), "\n", " ")
}

// relTime renders a compact relative timestamp for dashboard rows.
func relTime(deltaMS int64) string {
	if deltaMS < 0 {
		deltaMS = 0
	}
	min := deltaMS / 60000
	if min < 1 {
		return "now"
	}
	if min < 60 {
		return strconv.FormatInt(min, 10) + "m"
	}
	h := min / 60
	if h < 24 {
		return strconv.FormatInt(h, 10) + "h"
	}
	return strconv.FormatInt(h/24, 10) + "d"
}

// finalizeScreen trims or pads lines to exactly height rows of width columns.
func finalizeScreen(lines []string, width, height int) []string {
	if len(lines) > height {
		lines = lines[:height]
	}
	for len(lines) < height {
		lines = append(lines, "")
	}
	for i := range lines {
		lines[i] = textutil.Pad(textutil.Truncate(lines[i], width), width)
	}
	return lines
}

// rosterCounts returns the header chip counts for the current roster.
func rosterCounts(st *reducer.UiState) map[string]int {
	out := map[string]int{}
	if st == nil {
		return out
	}
	for _, r := range st.Roster {
		if r.IsSubagent || r.ParentSessionID != "" {
			continue
		}
		out[r.Activity]++
	}
	return out
}
