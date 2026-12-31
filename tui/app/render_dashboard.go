package app

import (
	"os"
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

	composer := m.renderDashboardComposer(width, height, len(lines)+len(peek))
	footerRows := len(composer) + 1 // composer + bottom status/hints row
	listSpace := height - len(lines) - len(peek) - footerRows
	if listSpace < 0 {
		peek = nil
		composer = m.renderDashboardComposer(width, height, len(lines))
		footerRows = len(composer) + 1
		listSpace = height - len(lines) - footerRows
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
		for len(lines) < height-len(peek)-footerRows {
			lines = append(lines, "")
		}
	}

	for _, pl := range peek {
		if len(lines) < height-footerRows {
			lines = append(lines, pl)
		}
	}

	for len(lines) < height-footerRows {
		lines = append(lines, "")
	}
	m.composerTop = len(lines)
	lines = append(lines, composer...)
	lines = append(lines, "")
	return finalizeScreen(lines, width, height)
}

func (m *Model) renderDashboardComposer(width, height, chromeRows int) []string {
	th := m.cfg.Theme
	if !boxedComposerFits(width, height, chromeRows) {
		return []string{
			paint(th, "muted", false, strings.Repeat("─", maxInt(width, 0))),
			m.dashboardDispatchLine(width),
		}
	}
	caption := []string{m.dashboardWorkspaceLabel()}
	focused := m.dashSearch || m.dashDraft != "" || m.selectedDashboardSession() == ""
	topCaption := ""
	if m.dashSearch {
		topCaption = "Search"
	}
	body := []string{m.dashboardDispatchLine(maxInt(width-2, 1))}
	return renderBoxedComposer(th, width, focused, caption, body, topCaption)
}

func (m *Model) dashboardWorkspaceLabel() string {
	dir := strings.TrimSpace(m.cfg.Cwd)
	if dir == "" {
		dir, _ = os.Getwd()
	}
	return shortenHomePath(dir)
}

func shortenHomePath(p string) string {
	if p == "" {
		return ""
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if p == home {
			return "~"
		}
		if strings.HasPrefix(p, home+"/") {
			return "~" + strings.TrimPrefix(p, home)
		}
	}
	return p
}

func (m *Model) dashboardShortcutStrip(width int) string {
	th := m.cfg.Theme
	group := "state"
	if m.dashGrouping == dashboard.GroupByDir {
		group = "dir"
	}
	strip := " [n] New  [/] Search  [Tab] Peek  [Ctrl+G] Group:" + group +
		"  [Ctrl+T] Pin  [?] Help"
	return paint(th, "muted", false, textutil.Truncate(strip, width))
}

func (m *Model) dashboardEmptyState(listSpace, width int) []string {
	th := m.cfg.Theme
	out := make([]string, listSpace)
	if listSpace < 2 {
		return out
	}
	if listSpace >= 8 && width >= 44 {
		ruleW := minInt(width-8, 44)
		block := []string{
			centerLine(th, "accent", true, "◆ wonderful", width),
			centerLine(th, "", true, "No active sessions", width),
			centerLine(th, "muted", false, strings.Repeat("─", ruleW), width),
		}
		if ws := m.dashboardWorkspaceLabel(); ws != "" {
			block = append(block, centerLine(th, "muted", false, ws, width))
		}
		block = append(block,
			"",
			centerLine(th, "muted", false, "Press n to start a new session, or type a task below", width),
			centerStyledLine(th,
				paint(th, "accent", true, "n")+paint(th, "muted", false, " new  ·  ")+
					paint(th, "accent", true, "/")+paint(th, "muted", false, " search  ·  ")+
					paint(th, "accent", true, "?")+paint(th, "muted", false, " help"),
				width),
		)
		top := (listSpace - len(block)) / 2
		if top < 0 {
			top = 0
		}
		for i, line := range block {
			if top+i < listSpace {
				out[top+i] = line
			}
		}
		return out
	}
	out[listSpace/2-1] = centerLine(th, "accent", true, "No active sessions", width)
	out[listSpace/2] = centerLine(th, "muted", false,
		"Press n to start a new session, or type a task below", width)
	return out
}

func (m *Model) renderDashboardRow(r dashboard.Row, selected bool, width int, nowMS int64) string {
	th := m.cfg.Theme
	if r.Kind == dashboard.RowSectionHeader {
		label := " ── " + r.Label + " (" + strconv.Itoa(r.Count) + ") ────"
		return paint(th, "muted", false, textutil.Truncate(label, width))
	}
	if r.Kind == dashboard.RowMore {
		return paint(th, "muted", false, textutil.Truncate("  "+r.Label, width))
	}
	title := r.Entry.Title
	if title == "" {
		title = r.Entry.SessionID
	}
	if selected {
		sp := surfaceSpaces(th, 1)
		left := paintSurface(th, "accent", true, "▌ ") + paintSurface(th, "accent", true, title)
		if r.Entry.Pinned || m.dashPinned[r.Entry.SessionID] {
			left += sp + paintSurface(th, "accent", true, "★ ")
		}
		left += sp + activityBadgeSurface(th, r.Entry.Activity, spinnerFrame(m.spinnerFrame))
		if r.Entry.LastTurnSummary != "" {
			left += sp + paintSurface(th, "muted", false, "· "+plainMarkdown(oneLineText(r.Entry.LastTurnSummary)))
		}
		right := paintSurface(th, "muted", false, relTime(nowMS-r.Entry.LastChangeUnixMS)+" ")
		return joinLeftRightSurface(th, left, right, width)
	}
	sp := bgSpaces(th, 1)
	left := bgSpaces(th, 2) + paint(th, "", false, title)
	if r.Entry.Pinned || m.dashPinned[r.Entry.SessionID] {
		left += sp + paint(th, "accent", true, "★ ")
	}
	left += sp + activityBadge(th, r.Entry.Activity, spinnerFrame(m.spinnerFrame))
	if r.Entry.LastTurnSummary != "" {
		left += sp + paint(th, "muted", false, "· "+plainMarkdown(oneLineText(r.Entry.LastTurnSummary)))
	}
	right := paint(th, "muted", false, relTime(nowMS-r.Entry.LastChangeUnixMS)+" ")
	return joinLeftRightBg(th, left, right, width)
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
