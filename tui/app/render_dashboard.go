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
	pad := layoutPad(width)
	inner := maxInt(width-2*pad, 1)
	now := m.now().UnixMilli()
	rows := dashboard.BuildDashboardRows(rosterSlice(m.state), m.dashboardOptions(), now)
	counts := rosterCounts(m.state)

	lines := headerLines(th, "wonderful / Dashboard", counts, width, "")
	lines = append(lines, insetLine(m.dashboardShortcutStrip(inner), pad, width))
	if height >= 14 {
		lines = append(lines, "") // breathing row below shortcut strip
	}

	if m.deleteArmedID != "" {
		title := m.deleteArmedID
		if row, ok := m.state.Roster[m.deleteArmedID]; ok && row.Title != "" {
			title = row.Title
		}
		warn := `Press Delete again to delete "` + title + `" · Esc to cancel`
		lines = append(lines, insetLine(paint(th, "danger", true, textutil.Truncate(warn, inner)), pad, width))
	}

	var peek []string
	if m.dashPeek {
		if sid := m.selectedDashboardSession(); sid != "" {
			title := sid
			if row, ok := m.state.Roster[sid]; ok && row.Title != "" {
				title = row.Title
			}
			peek = append(peek, "", insetLine(paint(th, "muted", false, textutil.Truncate("── preview: "+title+" ──", inner)), pad, width))
			for _, pl := range peekLines(m.state.Sessions[sid], inner) {
				peek = append(peek, insetLine(paint(th, "muted", false, textutil.Truncate("  "+pl, inner)), pad, width))
			}
		}
	}

	composer := m.renderDashboardComposer(width, height, len(lines)+len(peek))
	preGap := 0
	if height >= 12 {
		preGap = 1
	}
	footerRows := len(composer) + 1 + preGap // gap + composer + bottom footer
	listSpace := height - len(lines) - len(peek) - footerRows
	if listSpace < 0 {
		peek = nil
		preGap = 0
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
		emitted := 0
		seenSection := false
		for i, r := range rows {
			if r.Kind == dashboard.RowSectionHeader {
				if seenSection && emitted+2 <= listSpace {
					lines = append(lines, "")
					emitted++
				}
				seenSection = true
			}
			if emitted >= listSpace {
				break
			}
			isSel := i == m.selected
			lines = append(lines, insetLine(m.renderDashboardRow(r, isSel, inner, now), pad, width))
			emitted++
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

	for len(lines) < height-len(composer)-1 {
		lines = append(lines, "")
	}
	m.composerTop = len(lines)
	lines = append(lines, composer...)
	lines = append(lines, "")
	return finalizeScreen(lines, width, height)
}

func (m *Model) renderDashboardComposer(width, height, chromeRows int) []string {
	th := m.cfg.Theme
	pad := layoutPad(width)
	inner := maxInt(width-2*pad, 1)
	if !boxedComposerFits(width, height, chromeRows) {
		return []string{
			insetLine(paint(th, "border", false, strings.Repeat("─", inner)), pad, width),
			insetLine(m.dashboardDispatchLine(inner), pad, width),
		}
	}
	caption := []string{m.dashboardWorkspaceLabel()}
	focused := m.dashSearch || m.dashDraft != "" || m.selectedDashboardSession() == ""
	topCaption := ""
	if m.dashSearch {
		topCaption = "Search"
	}
	body := []string{m.dashboardDispatchLine(composerContentWidth(width))}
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
	strip := "[n] New   [/] Search   [Tab] Peek   [Ctrl+G] Group:" + group +
		"   [Ctrl+T] Pin   [?] Help"
	return paint(th, "muted", false, textutil.Truncate(strip, width))
}

func (m *Model) dashboardEmptyState(listSpace, width int) []string {
	th := m.cfg.Theme
	out := make([]string, listSpace)
	if listSpace < 2 {
		return out
	}
	if listSpace >= 10 && width >= 44 {
		ruleW := minInt(width-12, 40)
		block := []string{
			centerLine(th, "accent", true, "◆ wonderful", width),
			centerLine(th, "", true, "No active sessions", width),
			"",
			centerLine(th, "border", false, strings.Repeat("─", ruleW), width),
		}
		if ws := m.dashboardWorkspaceLabel(); ws != "" {
			block = append(block, centerLine(th, "muted", false, ws, width))
		}
		block = append(block,
			"",
			centerLine(th, "muted", false, "Press n to start a new session, or type a task below", width),
			"",
			centerStyledLine(th,
				paint(th, "accent", true, "n")+paint(th, "muted", false, " new   ·   ")+
					paint(th, "accent", true, "/")+paint(th, "muted", false, " search   ·   ")+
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
		label := "── " + r.Label + " (" + strconv.Itoa(r.Count) + ") ────"
		return paint(th, "muted", false, textutil.Truncate(label, width))
	}
	if r.Kind == dashboard.RowMore {
		return paint(th, "muted", false, textutil.Truncate("  "+r.Label, width))
	}
	title := r.Entry.Title
	if title == "" {
		title = r.Entry.SessionID
	}
	prefix := "  "
	name := title
	if selected {
		prefix = paint(th, "accent", true, "▌ ")
		name = paint(th, "accent", true, title)
	}
	left := prefix + name
	if r.Entry.Pinned || m.dashPinned[r.Entry.SessionID] {
		left += " " + paint(th, "accent", true, "★ ")
	}
	left += "  " + activityBadge(th, r.Entry.Activity, spinnerFrame(m.spinnerFrame))
	if r.Entry.LastTurnSummary != "" {
		left += "  " + paint(th, "muted", false, "· "+plainMarkdown(oneLineText(r.Entry.LastTurnSummary)))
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

// themeTag returns the key-mode label shown on the right of the status bar.
func (m *Model) themeTag() string {
	if m.vimMode {
		return "[VIM]"
	}
	return "[SIMPLE]"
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
