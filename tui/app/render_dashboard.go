package app

import (
	"strconv"
	"strings"

	"github.com/crayonlu/wonderful/tui/dashboard"
	"github.com/crayonlu/wonderful/tui/reducer"
	"github.com/crayonlu/wonderful/tui/textutil"
	"github.com/crayonlu/wonderful/tui/theme"
)

func peekLines(sm *reducer.SessionModel, width int) []string {
	if sm == nil || len(sm.Entries) == 0 {
		return nil
	}
	start := len(sm.Entries) - 3
	if start < 0 {
		start = 0
	}
	var lines []string
	for _, e := range sm.Entries[start:] {
		text := e.Text
		if text == "" {
			text = e.Title
		}
		if text != "" {
			if e.Kind == reducer.EntryUser {
				text = stripHarnessUserText(text)
			}
			if text != "" {
				lines = append(lines, textutil.Truncate(oneLineText(text), maxInt(width-4, 4)))
			}
		}
	}
	return lines
}

const dashboardFooterHints = "↑/↓ select · Enter open · n new · / search · Tab peek · ? help"

// renderDashboardLines renders the full themed dashboard screen.
func (m *Model) renderDashboardLines(width, height int) []string {
	th := m.cfg.Theme
	now := m.now().UnixMilli()
	rows := dashboard.BuildDashboardRows(rosterSlice(m.state), m.dashboardOptions(), now)
	counts := rosterCounts(m.state)

	lines := headerLines(th, "wonderful / Dashboard", counts, width, "")
	lines = append(lines, m.dashboardShortcutStrip(width))

	if m.deleteArmedID != "" {
		title := m.deleteArmedID
		if row, ok := m.state.Roster[m.deleteArmedID]; ok && row.Title != "" {
			title = row.Title
		}
		warn := `Press Delete again to delete "` + title + `" · Esc to cancel`
		lines = append(lines, paint(th, "danger", true, textutil.Truncate(warn, width)))
	}

	var peek []string
	if m.dashPeek {
		if sid := m.selectedDashboardSession(); sid != "" {
			title := sid
			if row, ok := m.state.Roster[sid]; ok && row.Title != "" {
				title = row.Title
			}
			peek = append(peek, paint(th, "muted", false, textutil.Truncate("── preview: "+title+" ──", width)))
			for _, pl := range peekLines(m.state.Sessions[sid], width) {
				peek = append(peek, paint(th, "muted", false, textutil.Truncate("  "+pl, width)))
			}
		}
	}

	listSpace := height - len(lines) - len(peek) - 3
	if listSpace < 0 {
		peek = nil
		listSpace = height - len(lines) - 3
	}
	if listSpace < 0 {
		listSpace = 0
	}

	if len(rows) == 0 && !m.dashSearch {
		lines = append(lines, m.dashboardEmptyState(listSpace, width)...)
	} else {
		for i, r := range rows {
			if i >= listSpace {
				break
			}
			lines = append(lines, m.renderDashboardRow(r, i == m.selected, width, now))
		}
		for len(lines) < 3+listSpace {
			lines = append(lines, "")
		}
	}

	for _, pl := range peek {
		if len(lines) < height-3 {
			lines = append(lines, pl)
		}
	}

	for len(lines) < height-3 {
		lines = append(lines, "")
	}
	lines = append(lines, paint(th, "muted", false, strings.Repeat("─", width)))
	lines = append(lines, m.dashboardDispatchLine(width))
	lines = append(lines, "")
	return finalizeScreen(lines, width, height)
}

func (m *Model) dashboardShortcutStrip(width int) string {
	th := m.cfg.Theme
	group := "state"
	if m.dashGrouping == dashboard.GroupByDir {
		group = "dir"
	}
	strip := "[n] New  [/] Search  [Tab] Peek  [Ctrl+G] Group:" + group +
		"  [Ctrl+T] Pin  [?] Help"
	return paint(th, "muted", false, textutil.Truncate(strip, width))
}

func (m *Model) dashboardEmptyState(listSpace, width int) []string {
	th := m.cfg.Theme
	var out []string
	for len(out) < listSpace {
		out = append(out, "")
	}
	if listSpace >= 2 {
		out[len(out)/2-1] = centerLine(th, "accent", true, "No active sessions", width)
		out[len(out)/2] = centerLine(th, "muted", false,
			"Press n to start a new session, or type a task below", width)
	}
	return out
}

func (m *Model) renderDashboardRow(r dashboard.Row, selected bool, width int, nowMS int64) string {
	th := m.cfg.Theme
	if r.Kind == dashboard.RowSectionHeader {
		label := "── " + r.Label + " (" + strconv.Itoa(r.Count) + ") ────"
		return paint(th, "muted", false, textutil.Truncate(label, width))
	}
	if r.Kind == dashboard.RowMore {
		return paint(th, "muted", false, textutil.Truncate("  "+r.Label, width))
	}
	prefix := "  "
	if selected {
		prefix = paint(th, "accent", true, "▌ ")
	}
	title := r.Entry.Title
	if title == "" {
		title = r.Entry.SessionID
	}
	name := title
	if selected {
		name = paint(th, "accent", true, title)
	} else {
		name = paint(th, "", false, title)
	}
	left := prefix + name
	if r.Entry.Pinned || m.dashPinned[r.Entry.SessionID] {
		left += " " + paint(th, "accent", true, "★ ")
	}
	left += " " + activityBadge(th, r.Entry.Activity, spinnerFrame(m.spinnerFrame))
	if r.Entry.LastTurnSummary != "" {
		left += " " + paint(th, "muted", false, "· "+plainMarkdown(oneLineText(r.Entry.LastTurnSummary)))
	}
	right := paint(th, "muted", false, relTime(nowMS-r.Entry.LastChangeUnixMS))
	return joinLeftRight(left, right, width)
}

func (m *Model) dashboardDispatchLine(width int) string {
	th := m.cfg.Theme
	if m.dashSearch {
		return paint(th, "accent", false, textutil.Truncate("Search: "+m.dashFilter, width))
	}
	if m.dashDraft != "" {
		return paint(th, "accent", true, "› ") +
			paint(th, "", false, textutil.Truncate(m.dashDraft, maxInt(width-3, 0))) +
			paint(th, "accent", true, "▏")
	}
	return paint(th, "accent", true, "› ") +
		paint(th, "muted", false, textutil.Truncate("type a task or press n for a new session", width-2))
}

// renderStatusBadge returns the semantic connection badge text (empty when ready).
func (m *Model) connectionBadge() string {
	switch m.state.Conn.State {
	case "connecting", "reconnecting":
		return "[reconnecting…]"
	case "closed", "offline":
		return "[offline]"
	default:
		return ""
	}
}

// themeTag returns the mode/theme label shown on the right of the status bar.
func (m *Model) themeTag() string {
	mode := "[SIMPLE]"
	if m.vimMode {
		mode = "[VIM]"
	}
	return mode + " " + m.themeName
}

// paintStatusText applies semantic colouring to the configured status items.
// When the context alarm watermark is crossed, "<pct>% ctx" is emphasised in
// bold NeedsInput (amber) so the compaction warning is unmistakable.
func paintStatusText(th theme.Theme, s string, contextAlarm bool) string {
	if s == "" || isMono(th) {
		return s
	}
	parts := strings.Split(s, " │ ")
	for i, part := range parts {
		if contextAlarm && strings.HasSuffix(part, "% ctx") {
			parts[i] = paint(th, "needs_input", true, part)
			continue
		}
		slot := "muted"
		if strings.HasPrefix(part, "[reconnecting") {
			slot = "needs_input"
		} else if strings.HasPrefix(part, "[offline]") {
			slot = "danger"
		} else if strings.HasSuffix(part, "s") && strings.TrimSuffix(part, "s") != "" {
			if _, err := strconv.Atoi(strings.TrimSuffix(part, "s")); err == nil {
				slot = "working"
			}
		}
		parts[i] = paint(th, slot, false, part)
	}
	return strings.Join(parts, paint(th, "muted", false, " │ "))
}
