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
	pad := m.layoutPad(width)
	inner := m.contentWidth(width)
	now := m.now().UnixMilli()
	rows := dashboard.BuildDashboardRows(rosterSlice(m.state), m.dashboardOptions(), now)
	counts := rosterCounts(m.state)

	lines := m.headerLines(th, "wonderful", counts, width, "")
	if height >= 14 {
		lines = append(lines, "") // breathing row below header rule
	}

	if b := m.deleteBannerText(); b != "" {
		lines = append(lines, insetLine(paint(th, "danger", true, textutil.Truncate(b, inner)), pad, width))
	}
	if !m.dashSearch && m.dashFilter != "" {
		pill := `Filtered: "` + m.dashFilter + `" · Esc clear`
		lines = append(lines, insetLine(paint(th, "needs_input", false, textutil.Truncate(pill, inner)), pad, width))
	}

	var peek []string
	if m.dashPeek {
		if sid := m.selectedDashboardSession(); sid != "" {
			title := sid
			if row, ok := m.state.Roster[sid]; ok && row.Title != "" {
				title = row.Title
			}
			peek = append(peek, "", insetLine(paint(th, "muted", false, textutil.Truncate("preview · "+title, inner)), pad, width))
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

	m.dashRowY = map[int]int{}
	if len(rows) == 0 && !m.dashSearch && !m.hasDashboardSessions() {
		lines = append(lines, m.dashboardEmptyState(listSpace, width)...)
	} else if len(rows) == 0 && strings.TrimSpace(m.dashFilter) != "" {
		lines = append(lines, m.dashboardNoMatchState(listSpace, width)...)
	} else {
		cols := m.dashboardColumnWidths(rows, inner, now)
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
			m.dashRowY[len(lines)] = i
			isSel := i == m.selected
			lines = append(lines, insetLine(m.renderDashboardRow(r, isSel, inner, now, cols), pad, width))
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
	pad := m.layoutPad(width)
	inner := m.contentWidth(width)
	if !boxedComposerFits(width, height, chromeRows) {
		return []string{
			insetLine(paint(th, "border", false, strings.Repeat("─", inner)), pad, width),
			insetLine(m.dashboardDispatchLine(inner, false), pad, width),
		}
	}
	focused := (m.dashSearch || m.dashFocus == dashboard.ZoneDispatch || m.dashDraft != "" || !m.hasDashboardSessions()) &&
		!m.modalOverlayCapturingKeys()
	topCaption := ""
	if m.dashRenameSID != "" {
		topCaption = "Rename · Enter save · Esc cancel"
	} else if m.dashSearch {
		topCaption = "Search"
	} else if n := len(m.attachmentsFor("dash")); n > 0 {
		topCaption = itoa(n) + " image(s) attached · Enter send"
	}
	body := []string{m.dashboardDispatchLine(m.composerContentWidth(width), true)}
	return m.renderBoxedComposer(th, width, focused, body, topCaption)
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

func (m *Model) dashboardEmptyState(listSpace, width int) []string {
	th := m.cfg.Theme
	out := make([]string, listSpace)
	if listSpace < 2 {
		return out
	}
	block := []string{
		centerLine(th, "", true, "No active sessions", width),
		centerLine(th, "muted", false, "Type a task below to begin", width),
	}
	if listSpace < len(block) {
		out[listSpace/2-1] = centerLine(th, "", true, "No active sessions", width)
		if listSpace/2 < listSpace {
			out[listSpace/2] = centerLine(th, "muted", false, "Type a task below to begin", width)
		}
		return out
	}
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

func (m *Model) dashboardNoMatchState(listSpace, width int) []string {
	th := m.cfg.Theme
	out := make([]string, listSpace)
	if listSpace < 2 {
		return out
	}
	block := []string{
		centerLine(th, "", true, "No matching sessions", width),
		centerLine(th, "muted", false, "Press Esc to clear filter", width),
	}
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

// dashboardColumns holds fixed display widths for dashboard session columns.
// Title, badge, summary, and time cells are padded to these exact widths so
// every row lines up vertically regardless of title length or pin state.
type dashboardColumns struct {
	title     int
	badge     int
	summary   int
	time      int
	showBadge bool
}

// dashboardGroupConveysActivity reports whether the row's section header already
// states this row's activity (e.g. rows under Idle (N) in state grouping), making
// a repeated per-row status badge redundant.
func dashboardGroupConveysActivity(r dashboard.Row) bool {
	act := r.Entry.Activity
	if act == "" {
		act = "idle"
	}
	return r.Group != "pinned" && r.Group == act
}

func (m *Model) dashboardColumnWidths(rows []dashboard.Row, inner int, nowMS int64) dashboardColumns {
	badgeW, timeW := 6, 3
	showBadge := false
	for _, r := range rows {
		if r.Kind != dashboard.RowEntry {
			continue
		}
		if !dashboardGroupConveysActivity(r) {
			showBadge = true
		}
		tw := textutil.Width(relTime(nowMS - r.Entry.LastChangeUnixMS))
		timeW = max(timeW, min(tw, 8))
	}
	cols := dashboardColumns{time: timeW, showBadge: showBadge}
	fixed := 2 + 2 + 2 + timeW // prefix(2) + pin slot(2) + time gap(2) + time cell
	if showBadge {
		for _, r := range rows {
			if r.Kind != dashboard.RowEntry {
				continue
			}
			bw := textutil.Width(activityBadge(m.cfg.Theme, r.Entry.Activity, spinnerFrame(m.spinnerFrame)))
			badgeW = max(badgeW, min(bw, 16))
		}
		cols.badge = badgeW
		fixed += 2 + badgeW
	}
	middle := max(inner-fixed, 0)
	const minTitleW = 12
	const summaryMinTotal = 16 // 2-col gap + 14 summary cells minimum
	if middle >= minTitleW+summaryMinTotal {
		cols.title = min(middle-summaryMinTotal, max(minTitleW, middle*45/100))
		cols.summary = middle - cols.title - 2
	} else {
		// Narrow terminal: omit summary column and give its budget to the title.
		cols.title = middle
	}
	return cols
}

func (m *Model) renderDashboardRow(r dashboard.Row, selected bool, width int, nowMS int64, cols dashboardColumns) string {
	th := m.cfg.Theme
	if r.Kind == dashboard.RowSectionHeader {
		collapsed := r.Group == "inactive"
		if v, ok := m.dashCollapsed[r.Group]; ok {
			collapsed = v
		}
		glyph := "▾ "
		if collapsed {
			glyph = "▸ "
		}
		label := glyph + dashboardSectionTitle(r.Label) + " (" + strconv.Itoa(r.Count) + ")"
		return paint(th, "muted", false, textutil.Truncate(label, width))
	}
	if r.Kind == dashboard.RowMore {
		return paint(th, "muted", false, textutil.Truncate("  "+r.Label, width))
	}
	if width < 1 {
		return ""
	}
	title := oneLineText(r.Entry.Title)
	if title == "" {
		title = r.Entry.SessionID
	}
	prefix := "  "
	if selected {
		prefix = paint(th, "accent", true, "▌ ")
	}
	pinRaw := ""
	if r.Entry.Pinned || m.dashPinned[r.Entry.SessionID] {
		pinRaw = paint(th, "muted", false, "★")
	}
	pinCell := textutil.Pad(pinRaw, 2)

	truncTitle := textutil.Truncate(title, cols.title)
	name := truncTitle
	if selected {
		name = paint(th, "accent", true, truncTitle)
	}
	titleCell := textutil.Pad(name, cols.title)
	badgeCell := textutil.Pad(activityBadge(th, r.Entry.Activity, spinnerFrame(m.spinnerFrame)), cols.badge)

	var b strings.Builder
	b.WriteString(prefix)
	b.WriteString(titleCell)
	b.WriteString(pinCell)
	if cols.showBadge {
		b.WriteString("  ")
		b.WriteString(badgeCell)
	}
	if cols.summary > 0 {
		sumCell := ""
		if sum := plainMarkdown(oneLineText(r.Entry.LastTurnSummary)); sum != "" {
			sumCell = "· " + sum
		}
		b.WriteString("  ")
		b.WriteString(paint(th, "muted", false, textutil.Pad(textutil.Truncate(sumCell, cols.summary), cols.summary)))
	}
	b.WriteString("  ")
	// Grok's hover/click [✗]: armed row swaps its age cell for a [✗] confirm target.
	if m.deleteArmedID != "" && r.Entry.SessionID == m.deleteArmedID {
		cell := "[✗]"
		padLeft := max(cols.time-textutil.Width(cell), 0)
		b.WriteString(strings.Repeat(" ", padLeft))
		b.WriteString(paint(th, "danger", true, cell))
		return textutil.Pad(b.String(), width)
	}
	rt := relTime(nowMS - r.Entry.LastChangeUnixMS)
	padLeft := max(cols.time-textutil.Width(rt), 0)
	b.WriteString(strings.Repeat(" ", padLeft))
	b.WriteString(paint(th, "muted", false, rt))
	return textutil.Pad(b.String(), width)
}

func (m *Model) dashboardDispatchLine(width int, boxed bool) string {
	th := m.cfg.Theme
	if m.dashRenameSID != "" {
		if !boxed {
			return paint(th, "accent", true, "Rename: ") + m.dashRenameText + "▏"
		}
		return paint(th, "accent", true, "Rename: ") +
			composerLineDisplay(th, m.dashRenameText, maxInt(width-8, 1), true, m.dashRenamePos)
	}
	if m.dashSearch {
		if !boxed {
			return paint(th, "accent", false, textutil.Truncate("Search: "+m.dashFilter+"▏", width))
		}
		if m.dashFilter == "" {
			return paint(th, "accent", true, "› ") +
				paint(th, "accent", true, "▏") +
				paint(th, "muted", false, textutil.Truncate("Filter sessions…", maxInt(width-3, 0)))
		}
		avail := maxInt(width-2, 1)
		return paint(th, "accent", true, "› ") +
			composerLineDisplay(th, m.dashFilter, avail, true, len([]rune(m.dashFilter)))
	}
	focused := (m.dashFocus == dashboard.ZoneDispatch || m.dashDraft != "" || !m.hasDashboardSessions()) &&
		!m.modalOverlayCapturingKeys()
	if m.dashDraft != "" {
		avail := maxInt(width-2, 1)
		display := composerLineDisplay(th, m.dashDraft, avail, focused, m.dashCursorOf())
		return paint(th, "accent", true, "› ") + display
	}
	if focused && m.dashFocus == dashboard.ZoneDispatch {
		return paint(th, "accent", true, "› ") +
			paint(th, "accent", true, "▏") +
			paint(th, "muted", false, textutil.Truncate("Start a task…", maxInt(width-3, 0)))
	}
	// Reserve the same 1-cell caret slot as the focused state so the placeholder
	// text does not shift horizontally when focus moves to the session list.
	return paint(th, "accent", true, "› ") + " " +
		paint(th, "muted", false, textutil.Truncate("Start a task…", max(width-3, 0)))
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

// themeTag returns the key-mode label shown on the right of the footer.
// Default mode stays unlabeled so the chrome stays quiet.
func (m *Model) themeTag() string {
	if m.promptFocused && m.promptVimNormal {
		return "[NORMAL]"
	}
	if m.vimMode {
		return "[VIM]"
	}
	return ""
}

// paintStatusText applies semantic colouring to the configured status items.
// When the context alarm watermark is crossed, "<pct>% ctx" is emphasised in
// bold NeedsInput (amber) so the compaction warning is unmistakable.
func paintStatusText(th theme.Theme, s string, contextAlarm bool) string {
	if s == "" || isMono(th) {
		return s
	}
	parts := strings.Split(s, " · ")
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
	return strings.Join(parts, paint(th, "muted", false, " · "))
}

func dashboardSectionTitle(label string) string {
	switch label {
	case "pinned":
		return "Pinned"
	case "needs_input":
		return "Needs input"
	case "working":
		return "Working"
	case "idle":
		return "Idle"
	case "inactive":
		return "Inactive"
	case "completed":
		return "Completed"
	case "failed":
		return "Failed"
	default:
		return label
	}
}
