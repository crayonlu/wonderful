package app

import (
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/dashboard"
	"github.com/crayonlu/wonderful/tui/reducer"
	"github.com/crayonlu/wonderful/tui/shortcuts"
	"github.com/crayonlu/wonderful/tui/status"
	"github.com/crayonlu/wonderful/tui/textutil"
	"github.com/crayonlu/wonderful/tui/theme"
)

// shortcutsMinHeight is the minimum screen height that can afford a dedicated
// shortcuts bar below the session status line (issue 0849).
const shortcutsMinHeight = 8

// overlayBgLine pads dst to exactly width visible columns so every row cleanly
// overwrites the previous frame on the terminal's native canvas.
func overlayBgLine(_ theme.Theme, dst string, width int) string {
	return textutil.Pad(textutil.Truncate(dst, width), width)
}

// View renders the connected TUI on the alternate screen.
func (m *Model) View() tea.View {
	width := clampInt(m.size.Width, minWidth, maxWidth)
	height := clampInt(m.size.Height, minHeight, maxHeight)
	v := tea.NewView(m.renderScreen(width, height))
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	return v
}

func (m *Model) renderScreen(width, height int) string {
	lines := m.renderScreenLines(width, height)
	m.overlayErrors(lines, width, height)
	m.overlayStatus(lines, width)
	m.overlayShortcuts(lines, width)
	m.overlayPalette(lines, width, height)
	m.overlayModal(lines, width, height)
	for i := range lines {
		// Bubble Tea parses View content into cells and drops CSI erase
		// sequences, so every row must itself occupy the full terminal width.
		// Theme-background spaces are drawn; trailing unstyled spaces are not
		// a reliable clear on a real PTY.
		lines[i] = overlayBgLine(m.cfg.Theme, lines[i], width)
	}
	return strings.Join(lines, "\n")
}

func (m *Model) renderScreenLines(width, height int) []string {
	if m.state.View == reducer.ViewSession {
		return m.renderSessionLines(width, height)
	}
	m.composerTop = height - 3
	return m.renderDashboardLines(width, height)
}

func (m *Model) overlayErrors(lines []string, width, height int) {
	th := m.cfg.Theme
	pad := layoutPad(width)
	inner := maxInt(width-2*pad, 1)
	idx := clampInt(m.composerTop-1, 1, maxInt(height-2, 1))
	if m.notice != "" && idx >= 1 {
		lines[idx] = overlayBgLine(th, insetLine(paint(th, "needs_input", false, textutil.Truncate("! "+m.notice, inner)), pad, width), width)
		idx--
	}
	for i := len(m.errors) - 1; i >= 0 && idx >= 1; i-- {
		lines[idx] = overlayBgLine(th, insetLine(paint(th, "danger", false, textutil.Truncate("! error: "+oneLineText(m.errors[i]), inner)), pad, width), width)
		idx--
	}
}

func (m *Model) overlayStatus(lines []string, width int) {
	th := m.cfg.Theme
	pad := layoutPad(width)
	inner := maxInt(width-2*pad, 1)
	right := paint(th, "muted", false, m.themeTag())
	if badge := m.connectionBadge(); badge != "" {
		slot := "needs_input"
		if badge == "[offline]" {
			slot = "danger"
		}
		right += " " + paint(th, slot, true, badge)
	}
	if m.state.View == reducer.ViewDashboard {
		avail := maxInt(inner-textutil.Width(right)-2, 0)
		left := paint(th, "muted", false, shortcuts.Bar(m.footerHints(), avail))
		lines[len(lines)-1] = overlayBgLine(th, insetLine(joinLeftRight(left, right, inner), pad, width), width)
		return
	}
	statusIdx := len(lines) - 1
	if len(lines) >= shortcutsMinHeight {
		statusIdx = len(lines) - 2
	}
	left := paintStatusText(th, m.renderStatusLine(inner), status.ContextAlarm(m.statusState()))
	lines[statusIdx] = overlayBgLine(th, insetLine(joinLeftRight(left, right, inner), pad, width), width)
}

// overlayShortcuts paints the bottom-most contextual shortcuts row in the
// session view. On short screens (< 8 rows) the status line keeps the last row.
func (m *Model) overlayShortcuts(lines []string, width int) {
	if m.state.View != reducer.ViewSession || len(lines) < shortcutsMinHeight {
		return
	}
	th := m.cfg.Theme
	pad := layoutPad(width)
	inner := maxInt(width-2*pad, 1)
	bar := shortcuts.Bar(m.footerHints(), inner)
	lines[len(lines)-1] = overlayBgLine(th, insetLine(paint(th, "muted", false, bar), pad, width), width)
}

// footerHints picks the hint set for the current overlay, view and turn state.
func (m *Model) footerHints() []shortcuts.Hint {
	switch {
	case m.helpOpen:
		return shortcuts.HelpHints()
	case m.paletteKind != paletteNone:
		return shortcuts.PaletteHints()
	case m.picker != nil || m.perm != nil || m.ask != nil || m.plan != nil || m.rewind != nil || m.historyOpen || m.queueOpen || m.todosOpen:
		return shortcuts.PickerHints()
	case m.state.View == reducer.ViewDashboard:
		return shortcuts.DashboardHints()
	}
	sid := m.activeSessionID()
	sm := m.state.Sessions[sid]
	child := sm != nil && sm.IsChild
	hints := shortcuts.SessionHints(m.promptFocused, m.isWorking(sid), child, m.vimMode)
	if child {
		v := m.parentSubagentView(sm)
		if v == nil || !v.HasCancelCap {
			out := hints[:0:0]
			for _, h := range hints {
				if h.Keys == "Ctrl+X" && h.Label == "cancel" {
					continue
				}
				out = append(out, h)
			}
			return out
		}
	}
	return hints
}

// overlayPalette renders the / or @ completion box strictly above the
// composer's top divider so the typed input line is always visible.
func (m *Model) overlayPalette(lines []string, width, height int) {
	if m.paletteKind == paletteNone || height < 4 {
		return
	}
	th := m.cfg.Theme
	header := "/ commands"
	switch m.paletteKind {
	case paletteAt:
		header = "@ files"
	case paletteArg:
		header = "/ arguments"
		if m.argBox != nil {
			header = "/ " + m.argBox.Kind
		}
	}
	contentW := paletteContentWidth(width)
	var body []string
	switch m.paletteKind {
	case paletteSlash:
		body = strings.Split(renderSlashPalette(m.palette, m.paletteSelected, contentW, m.cfg.Theme), "\n")
	case paletteArg:
		body = strings.Split(renderArgPalette(m.argBox, m.paletteSelected, contentW, m.cfg.Theme), "\n")
	default:
		body = strings.Split(renderAtPalette(m.atCands, m.paletteSelected, contentW, m.cfg.Theme), "\n")
	}
	body = append([]string{paint(th, "accent", true, header), ""}, body...)
	body = append(body, "", paint(th, "muted", false, "↑/↓ select · Tab complete · Enter run/apply · Esc close"))
	box := framePaletteBox(th, header, "accent", body, width)
	composerTop := clampInt(m.composerTop, 2, height-1)
	gap := 0
	if composerTop-len(box) >= 4 {
		gap = 1
	}
	avail := composerTop - 2 - gap // keep at least 2 header lines intact
	if avail <= 0 {
		gap = 0
		avail = composerTop - 2
	}
	if avail <= 0 {
		return
	}
	if len(box) > avail {
		box = box[len(box)-avail:]
	}
	start := composerTop - gap - len(box)
	for i, l := range box {
		if start+i < height-1 {
			lines[start+i] = overlayBgLine(th, l, width)
		}
	}
}

func (m *Model) overlayModal(lines []string, width, height int) {
	th := m.cfg.Theme
	var card []string
	switch {
	case m.helpOpen:
		card = m.renderHelpOverlay(width, height)
	case m.perm != nil:
		body := styledPermissionBody(*m.perm, width, minInt(height-2, 16), th)
		card = frameModal(th, "permission", "needs_input", body, width, height)
	case m.ask != nil:
		body := styledAskBody(*m.ask, width, minInt(height-2, 14), th)
		card = frameModal(th, "ask_user", "needs_input", body, width, height)
	case m.plan != nil:
		body := styledPlanBody(*m.plan, width, minInt(height-2, 20), th)
		card = frameModal(th, "plan review", "accent", body, width, height)
	case m.rewind != nil:
		body := styledRewindBody(m.rewind, width, minInt(height-2, 16), th)
		card = frameModal(th, "rewind", "accent", body, width, height)
	case m.picker != nil:
		body := renderPickerBody(m.picker, width, height, th)
		card = frameModal(th, m.picker.Title, "accent", body, width, height)
	case m.historyOpen:
		card = m.renderHistoryOverlay(width, height)
	case m.queueOpen:
		card = m.renderQueueOverlay(width, height)
	case m.todosOpen:
		card = m.renderTodosOverlay(width, height)
	default:
		return
	}
	for i, l := range card {
		if i < len(lines)-1 && l != "" {
			lines[i] = overlayBgLine(th, l, width)
		}
	}
}

func splitLines(s string, height, width int) []string {
	lines := strings.Split(s, "\n")
	if len(lines) > height {
		lines = lines[:height]
	}
	for len(lines) < height {
		lines = append(lines, "")
	}
	for i := range lines {
		lines[i] = textutil.Truncate(lines[i], width)
	}
	return lines
}

// dashboardEntryRows returns the navigable non-subagent roster rows in the
// exact order produced by dashboard.BuildDashboardRows.
func dashboardEntryRows(st *reducer.UiState) []reducer.RosterRow {
	if st == nil {
		return nil
	}
	rows := dashboard.BuildDashboardRows(rosterSlice(st), dashboard.DashboardViewOptions{}, time.Now().UnixMilli())
	out := make([]reducer.RosterRow, 0, len(rows))
	for _, r := range rows {
		if r.Kind == dashboard.RowEntry {
			out = append(out, r.Entry)
		}
	}
	return out
}

func rosterSlice(st *reducer.UiState) []reducer.RosterRow {
	if st == nil {
		return nil
	}
	ids := make([]string, 0, len(st.Roster))
	for id := range st.Roster {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]reducer.RosterRow, 0, len(ids))
	for _, id := range ids {
		out = append(out, st.Roster[id])
	}
	return out
}

func sortedRoster(st *reducer.UiState) []reducer.RosterRow { return dashboardEntryRows(st) }
