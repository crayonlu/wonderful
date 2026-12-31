package app

import (
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/crayonlu/wonderful/tui/dashboard"
	"github.com/crayonlu/wonderful/tui/reducer"
	"github.com/crayonlu/wonderful/tui/shortcuts"
	"github.com/crayonlu/wonderful/tui/status"
	"github.com/crayonlu/wonderful/tui/textutil"
	"github.com/crayonlu/wonderful/tui/theme"
)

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
	m.modalBounds = overlayBounds{}
	m.paletteBounds = overlayBounds{}
	m.paletteRowY = map[int]int{}
	m.modalRowY = map[int]int{}
	m.transcriptRowEntry = map[int]string{}
	lines := m.renderScreenLines(width, height)
	m.overlayErrors(lines, width, height)
	m.overlayFooter(lines, width)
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
	inner := contentWidth(width)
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

// overlayFooter paints one calm, horizontally balanced bottom row: metadata on
// the left, contextual key hints on the right, aligned to the outer gutter.
func (m *Model) overlayFooter(lines []string, width int) {
	if len(lines) == 0 {
		return
	}
	th := m.cfg.Theme
	pad := layoutPad(width)
	inner := contentWidth(width)
	left := m.footerLeft(th, inner)
	right := m.footerRight(th, inner, left)
	lines[len(lines)-1] = overlayBgLine(th, insetLine(joinLeftRight(left, right, inner), pad, width), width)
}

func (m *Model) footerLeft(th theme.Theme, inner int) string {
	if m.state.View == reducer.ViewDashboard {
		left := paint(th, "muted", false, textutil.Truncate(m.dashboardWorkspaceLabel(), inner))
		if badge := m.connectionBadge(); badge != "" {
			slot := "needs_input"
			if badge == "[offline]" {
				slot = "danger"
			}
			if left != "" {
				left += paint(th, "muted", false, " · ")
			}
			left += paint(th, slot, true, badge)
		}
		return left
	}
	return paintStatusText(th, m.renderStatusLine(inner), status.ContextAlarm(m.statusState()))
}

func (m *Model) footerRight(th theme.Theme, inner int, left string) string {
	badge := m.themeTag()
	reserve := 0
	if badge != "" {
		reserve = textutil.Width(badge) + 1
	}
	leftW := textutil.Width(left)
	budget := inner - reserve
	if leftW > 0 {
		budget = inner - minInt(leftW, inner/2) - 1 - reserve
	}
	if budget < 4 {
		budget = maxInt(inner-reserve-1, 1)
	}
	hints := paintFooterHints(th, m.footerHints(), budget)
	if badge == "" {
		return hints
	}
	tag := paint(th, "muted", false, badge)
	if hints == "" {
		return tag
	}
	return hints + " " + tag
}

// footerHints picks the hint set for the current overlay, view and turn state.
func (m *Model) footerHints() []shortcuts.Hint {
	switch {
	case m.helpOpen:
		return shortcuts.HelpHints()
	case m.paletteKind != paletteNone:
		return shortcuts.PaletteHints()
	case m.perm != nil:
		return shortcuts.PermissionHints()
	case m.picker != nil || m.ask != nil || m.plan != nil || m.rewind != nil || m.historyOpen || m.queueOpen || m.todosOpen:
		return shortcuts.PickerHints()
	case m.state.View == reducer.ViewDashboard && m.dashSearch:
		return shortcuts.DashboardSearchHints()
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
				if h.Keys == "^X" && h.Label == "cancel" {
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
	item := 0
	for i, l := range box {
		if start+i < height-1 {
			lines[start+i] = overlayBgLine(th, l, width)
			plain := strings.TrimSpace(ansi.Strip(l))
			if strings.Contains(plain, "╭") || strings.Contains(plain, "╰") {
				continue
			}
			inner := strings.TrimSpace(strings.ReplaceAll(plain, "│", ""))
			if inner == "" || inner == header {
				continue
			}
			m.paletteRowY[start+i] = item
			item++
		}
	}
	m.paletteBounds = boundsFromLines(box, start, width)
}

func (m *Model) overlayModal(lines []string, width, height int) {
	th := m.cfg.Theme
	var card []string
	switch {
	case m.helpOpen:
		card = m.renderHelpOverlay(width, height)
	case m.perm != nil:
		body := styledPermissionBody(*m.perm, width, minInt(height-2, 16), th)
		card = frameModalWithMax(th, "permission", "needs_input", body, width, height, modalMaxWidth, m.composerTop)
	case m.ask != nil:
		body := styledAskBody(*m.ask, width, minInt(height-2, 14), th)
		card = frameModalWithMax(th, "Question", "needs_input", body, width, height, modalMaxWidth, m.composerTop)
	case m.plan != nil:
		body := styledPlanBody(*m.plan, width, minInt(height-2, 20), th)
		card = frameModalWithMax(th, "plan review", "accent", body, width, height, modalPlanMaxWidth, m.composerTop)
	case m.rewind != nil:
		body := styledRewindBody(m.rewind, width, minInt(height-2, 16), th)
		card = frameModalWithMax(th, "rewind", "accent", body, width, height, modalMaxWidth, m.composerTop)
	case m.picker != nil:
		body := renderPickerBody(m.picker, width, height, th)
		card = frameModalWithMax(th, m.picker.Title, "accent", body, width, height, modalMaxWidth, m.composerTop)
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
	m.recordModalRows(card, width, height)
	m.modalBounds = boundsFromLines(card, 0, width)
}

// recordModalRows maps screen row Y to the selectable item index for the
// currently open overlay so mouse clicks can select or confirm that row.
func (m *Model) recordModalRows(card []string, width, height int) {
	switch {
	case m.picker != nil:
		m.recordPickerRows(card, width, height)
	case m.historyOpen:
		m.recordHistoryRows(card, width, height)
	case m.perm != nil:
		m.recordMarkedRows(card, m.perm.Selected, len(m.perm.Options), true)
	case m.ask != nil:
		n := 0
		if len(m.ask.Questions) > 0 {
			n = len(m.ask.Questions[m.ask.Page].Options)
		}
		m.recordMarkedRows(card, m.ask.Highlight, n, false)
	case m.plan != nil:
		m.recordMarkedRows(card, m.plan.Selected, 3, true)
	case m.rewind != nil:
		m.recordRewindRows(card)
	}
}

func (m *Model) recordRewindRows(card []string) {
	if m.rewind == nil {
		return
	}
	idx := 0
	for y, l := range card {
		if idx >= len(m.rewind.Points) {
			return
		}
		plain := ansi.Strip(l)
		if strings.Contains(plain, "#") && (strings.Contains(plain, selectMarker) || strings.Contains(plain, "  #") || strings.Contains(plain, "▌ #")) {
			m.modalRowY[y] = idx
			idx++
		}
	}
}

func (m *Model) recordPickerRows(card []string, width, height int) {
	items := m.picker.filtered()
	start := pickerVisibleStart(m.picker, width, height)
	idx := start
	for y, l := range card {
		if idx >= len(items) {
			return
		}
		plain := ansi.Strip(l)
		label := items[idx].Label
		if label == "" {
			label = items[idx].ID
		}
		if label != "" && strings.Contains(plain, label) &&
			(strings.Contains(plain, selectMarker) || strings.Contains(plain, "● ") || strings.Contains(plain, "  ")) {
			m.modalRowY[y] = idx
			idx++
		}
	}
}

func (m *Model) recordHistoryRows(card []string, width, height int) {
	items := m.drafts.History(m.activeSessionID())
	start := historyVisibleStart(m.historyIndex, width, height)
	idx := start
	for y, l := range card {
		if idx >= len(items) {
			return
		}
		plain := ansi.Strip(l)
		item := items[idx]
		if item != "" && strings.Contains(plain, item) &&
			(strings.Contains(plain, selectMarker) || strings.Contains(plain, "  ")) {
			m.modalRowY[y] = idx
			idx++
		}
	}
}

func (m *Model) recordMarkedRows(card []string, _ int, n int, numbered bool) {
	idx := 0
	for y, l := range card {
		if idx >= n {
			return
		}
		plain := strings.TrimSpace(ansi.Strip(l))
		if strings.Contains(plain, "╭") || strings.Contains(plain, "╰") {
			continue
		}
		marked := strings.Contains(plain, strings.TrimSpace(selectMarker)) || strings.Contains(ansi.Strip(l), selectMarker)
		check := strings.Contains(plain, "[ ] ") || strings.Contains(plain, "[x] ")
		num := false
		if numbered {
			num = numberedOptionLine(plain)
		}
		if marked || check || num {
			m.modalRowY[y] = idx
			idx++
		}
	}
}

func numberedOptionLine(plain string) bool {
	s := strings.TrimSpace(plain)
	s = strings.TrimPrefix(s, strings.TrimSpace(selectMarker))
	s = strings.TrimSpace(s)
	if len(s) < 2 {
		return false
	}
	return s[0] >= '1' && s[0] <= '9' && (s[1] == ')' || s[1] == '.')
}

func boundsFromLines(lines []string, originY, width int) overlayBounds {
	first, last := -1, -1
	left, right := width, 0
	for i, l := range lines {
		plain := ansi.Strip(l)
		if strings.Contains(plain, "╭") || strings.Contains(plain, "╰") || strings.Contains(plain, "│") {
			if first < 0 {
				first = i
			}
			last = i
			if x := strings.Index(plain, "╭"); x >= 0 && x < left {
				left = x
			}
			if x := strings.Index(plain, "╰"); x >= 0 && x < left {
				left = x
			}
			if x := strings.Index(plain, "│"); x >= 0 && x < left {
				left = x
			}
			if x := strings.LastIndex(plain, "╮"); x >= 0 && x+len("╮") > right {
				right = x + len("╮")
			}
			if x := strings.LastIndex(plain, "╯"); x >= 0 && x+len("╯") > right {
				right = x + len("╯")
			}
			if x := strings.LastIndex(plain, "│"); x >= 0 && x+len("│") > right {
				right = x + len("│")
			}
		}
	}
	if first < 0 || last < first || right <= left {
		return overlayBounds{}
	}
	return overlayBounds{X: left, Y: originY + first, W: right - left, H: last - first + 1}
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
