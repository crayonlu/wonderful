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

// isMono reports whether a theme has no colour values at all. In Mono mode
// every paint helper returns plain text so no stray ANSI escapes ever leak.
func isMono(th theme.Theme) bool {
	return th.FG == "" && th.Accent == "" && th.Muted == "" &&
		th.Working == "" && th.NeedsInput == "" && th.Success == "" &&
		th.Danger == "" && th.Bg == "" && th.Surface == ""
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

// paintSurface renders text on the elevated Surface background (used for user
// prompt bands and selected dashboard rows).
func paintSurface(th theme.Theme, slot string, bold bool, s string) string {
	if s == "" || isMono(th) {
		return s
	}
	st := th.SurfaceStyle(slot)
	if bold {
		st = st.Bold(true)
	}
	return st.Render(s)
}

// bgSpaces returns n visible columns of spaces painted with the theme
// background, so blank overlay rows stay opaque over the transcript underneath.
func bgSpaces(th theme.Theme, n int) string {
	if n <= 0 || isMono(th) || th.Bg == "" {
		return strings.Repeat(" ", maxInt(n, 0))
	}
	return th.Style("").Render(strings.Repeat(" ", n))
}

// surfaceSpaces returns n visible columns of spaces painted with the elevated
// Surface background (falling back to Bg when Surface is unset).
func surfaceSpaces(th theme.Theme, n int) string {
	if n <= 0 || isMono(th) || (th.Surface == "" && th.Bg == "") {
		return strings.Repeat(" ", maxInt(n, 0))
	}
	return th.SurfaceStyle("").Render(strings.Repeat(" ", n))
}

// themeBgSGR returns the SGR escape that sets th.Bg alone, without touching FG.
func themeBgSGR(th theme.Theme) string {
	if isMono(th) || th.Bg == "" {
		return ""
	}
	rendered := lipgloss.NewStyle().Background(lipgloss.Color(th.Bg)).Render("x")
	if i := strings.IndexByte(rendered, 'x'); i > 0 {
		return rendered[:i]
	}
	return ""
}

// borderStyle returns a lipgloss rounded border style coloured by the theme.
func borderStyle(th theme.Theme, slot, title string) lipgloss.Style {
	_ = title
	st := lipgloss.NewStyle().Border(lipgloss.RoundedBorder())
	if !isMono(th) {
		st = st.BorderForeground(lipgloss.Color(semanticColor(th, slot)))
		if th.Bg != "" {
			bg := lipgloss.Color(th.Bg)
			st = st.Background(bg).BorderBackground(bg)
		}
	}
	return st
}

func semanticColor(th theme.Theme, slot string) string {
	switch slot {
	case "muted":
		return th.Muted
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
	return joinLeftRightBg(theme.Theme{}, left, right, width)
}

// joinLeftRightBg is joinLeftRight with a theme-background gap so status rows
// overwrite the full width instead of leaving a transparent strip.
func joinLeftRightBg(th theme.Theme, left, right string, width int) string {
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
	return l + bgSpaces(th, gap) + right
}

// joinLeftRightSurface is joinLeftRight with the elevated Surface background gap.
func joinLeftRightSurface(th theme.Theme, left, right string, width int) string {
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
	return l + surfaceSpaces(th, gap) + right
}

// centerLine centers s within width visible columns on the theme background.
func centerLine(th theme.Theme, slot string, bold bool, s string, width int) string {
	return centerStyledLine(th, paint(th, slot, bold, s), width)
}

// centerStyledLine centers an already-styled string on the theme background.
func centerStyledLine(th theme.Theme, styled string, width int) string {
	if width < 1 {
		width = 1
	}
	w := textutil.Width(styled)
	if w >= width {
		return textutil.Truncate(styled, width)
	}
	left := (width - w) / 2
	return bgSpaces(th, left) + styled + bgSpaces(th, width-w-left)
}

// headerLines renders the two-line themed header: bold accent title with
// semantic status chips for non-zero counts, followed by a subtle rule with an
// optional pill.
func headerLines(th theme.Theme, title string, counts map[string]int, width int, pill string) []string {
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
	line0 := joinLeftRightBg(th, titlePart, strings.Join(chips, "  "), width)
	return []string{line0, horizontalRule(th, width, pill)}
}

// horizontalRule renders a muted ─ rule with an optional right-aligned pill.
func horizontalRule(th theme.Theme, width int, pill string) string {
	if width < 1 {
		width = 1
	}
	if pill == "" {
		return paint(th, "muted", false, strings.Repeat("─", width))
	}
	label := " " + pill + " "
	pw := textutil.Width(label)
	if pw >= width {
		return textutil.Truncate(paint(th, "needs_input", true, label), width)
	}
	base := paint(th, "muted", false, strings.Repeat("─", width-pw))
	return base + paint(th, "needs_input", true, label)
}

// activityBadge renders the semantic activity indicator for a session row.
func activityBadge(th theme.Theme, activity, frame string) string {
	return activityBadgePaint(th, activity, frame, paint)
}

// activityBadgeSurface renders the activity indicator on the elevated Surface bg.
func activityBadgeSurface(th theme.Theme, activity, frame string) string {
	return activityBadgePaint(th, activity, frame, paintSurface)
}

func activityBadgePaint(th theme.Theme, activity, frame string, fn func(theme.Theme, string, bool, string) string) string {
	switch activity {
	case "needs_input":
		return fn(th, "needs_input", true, "● needs_input")
	case "working":
		return fn(th, "working", true, frame+" working")
	case "idle":
		return fn(th, "muted", false, "○ idle")
	case "completed":
		return fn(th, "success", false, "✓ completed")
	case "failed":
		return fn(th, "danger", false, "✗ failed")
	case "inactive":
		return fn(th, "muted", false, "○ inactive")
	default:
		if activity == "" {
			activity = "idle"
		}
		return fn(th, "muted", false, "○ "+activity)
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
