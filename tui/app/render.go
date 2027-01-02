package app

import (
	"path/filepath"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/crayonlu/wonderful/tui/dashboard"
	"github.com/crayonlu/wonderful/tui/reducer"
	"github.com/crayonlu/wonderful/tui/rewind"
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
	if !m.decisionOpen() {
		m.overlayPalette(lines, width, height)
	}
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

func (m *Model) errorBannerRows() int {
	n := len(m.errors)
	if m.notice != "" {
		n++
	}
	return n
}

func (m *Model) sessionBottomStripRows(width, height int) int {
	if m.state.View != reducer.ViewSession || m.blockViewerOpen {
		return 0
	}
	sid := m.activeSessionID()
	sm := m.state.Sessions[sid]
	if sm != nil && sm.IsChild {
		return 0
	}
	if sm != nil && len(sm.SubagentIDs) > 0 {
		searchRows := 0
		if m.searchActive {
			searchRows = 1
		}
		cardRows := 2
		for _, id := range sm.SubagentIDs {
			if _, ok := sm.Subagents[id]; ok {
				cardRows++
			}
		}
		headerRows := 2
		if height >= 14 {
			headerRows = 3
		}
		composerRows := len(m.renderSessionComposer(sid, width, height, headerRows+searchRows))
		availCards := maxInt(height-headerRows-searchRows-composerRows-1, 0)
		return searchRows + minInt(cardRows, availCards)
	}
	rows := len(m.sessionLiveLines(sid, width, height))
	if m.searchActive {
		rows++
	}
	return rows
}

func (m *Model) overlayErrors(lines []string, width, height int) {
	if m.notice == "" && len(m.errors) == 0 {
		return
	}
	th := m.cfg.Theme
	pad := layoutPad(width)
	inner := contentWidth(width)
	stripRows := m.sessionBottomStripRows(width, height)
	minIdx := 1
	if height >= 4 {
		minIdx = 2 // preserve the 2-row header
	}
	idx := minInt(m.composerTop-stripRows-1, maxInt(height-2, 1))
	if m.notice != "" && idx >= minIdx {
		lines[idx] = overlayBgLine(th, insetLine(paint(th, "needs_input", false, textutil.Truncate("! "+m.notice, inner)), pad, width), width)
		idx--
	}
	for i := len(m.errors) - 1; i >= 0 && idx >= minIdx; i-- {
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
	// Fit complete status segments after reserving space for the actual hints.
	if avail := inner - textutil.Width(right) - 1; textutil.Width(left) > avail {
		left = m.footerLeft(th, maxInt(avail, 1))
	}
	lines[len(lines)-1] = overlayBgLine(th, insetLine(joinLeftRight(left, right, inner), pad, width), width)
}

func (m *Model) footerLeft(th theme.Theme, inner int) string {
	if m.state.View == reducer.ViewDashboard {
		path := m.dashboardWorkspaceLabel()
		var connection string
		if badge := m.connectionBadge(); badge != "" {
			slot := "needs_input"
			if badge == "[offline]" {
				slot = "danger"
			}
			connection = paint(th, slot, true, badge)
			inner -= textutil.Width(badge) + 3
		}
		if inner <= 0 || path == "" {
			return connection
		}
		if textutil.Width(path) > inner {
			path = filepath.Base(path)
		}
		left := paint(th, "muted", false, textutil.Truncate(path, inner))
		if connection != "" {
			return left + paint(th, "muted", false, " · ") + connection
		}
		return left
	}
	if m.statusLineType == "disabled" {
		if badge := m.connectionBadge(); badge != "" {
			return paintStatusText(th, badge, false)
		}
		return ""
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
	case m.settings != nil:
		return m.settingsFooterHints()
	case m.perm != nil:
		hints := shortcuts.PermissionHints()
		if i := m.perm.Selected; i >= 0 && i < len(m.perm.Options) && strings.HasPrefix(m.perm.Options[i].Kind, "reject") {
			for j := range hints {
				if hints[j].Keys == "Enter" {
					hints[j].Label = "confirm"
				}
			}
		}
		return hints
	case m.ask != nil:
		return shortcuts.AskHints()
	case m.plan != nil:
		return shortcuts.PlanHints()
	case m.paletteKind != paletteNone:
		return shortcuts.PaletteHints()
	case m.rewind != nil:
		return rewindFooterHints(m.rewind)
	case m.picker != nil:
		return shortcuts.PickerHints()
	case m.historyOpen:
		return shortcuts.HistoryHints()
	case m.queueOpen || m.todosOpen:
		return shortcuts.CloseHints()
	case m.blockViewerOpen:
		return shortcuts.BlockViewerHints()
	case m.searchActive:
		return shortcuts.SearchHints()
	case m.state.View == reducer.ViewDashboard && m.dashSearch:
		return shortcuts.DashboardSearchHints()
	case m.state.View == reducer.ViewDashboard:
		return shortcuts.DashboardHints()
	}
	sid := m.activeSessionID()
	sm := m.state.Sessions[sid]
	child := sm != nil && sm.IsChild
	if m.shortcutHints == "minimal" && !child && !m.isWorking(sid) && strings.TrimSpace(m.draftOf(sid)) == "" {
		return []shortcuts.Hint{{Keys: "?", Label: "help", Pinned: true}}
	}
	hints := shortcuts.SessionHints(m.promptFocused, m.isWorking(sid), child, m.vimMode)
	if m.promptFocused && !child {
		if m.isWorking(sid) && m.followUpBehavior == "queue" {
			for i := range hints {
				if hints[i].Keys == "Enter" {
					hints[i].Label = "queue"
				}
			}
		} else if !m.isWorking(sid) && m.multilineDefault {
			out := make([]shortcuts.Hint, 0, len(hints)+1)
			out = append(out, shortcuts.Hint{Keys: "Shift+Enter", Label: "send", Pinned: true},
				shortcuts.Hint{Keys: "Enter", Label: "newline"})
			out = append(out, hints[1:]...)
			hints = out
		}
	}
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
	if m.state.View == reducer.ViewSession && m.promptFocused &&
		m.paletteKind == paletteNone && m.draftOf(sid) != "" {
		out := make([]shortcuts.Hint, 0, len(hints))
		for _, h := range hints {
			if h.Keys == "?" && h.Label == "help" {
				continue
			}
			out = append(out, h)
		}
		return out
	}
	return hints
}

func rewindFooterHints(s *rewind.UIState) []shortcuts.Hint {
	if s == nil {
		return shortcuts.RewindPickerHints()
	}
	switch s.Phase {
	case rewind.PhaseConfirm:
		return shortcuts.RewindConfirmHints()
	case rewind.PhaseResult:
		canUndo := s.CanUndo
		if s.Result != nil {
			canUndo = s.Result.CanUndo
		}
		return shortcuts.RewindResultHints(canUndo)
	default:
		return shortcuts.RewindPickerHints()
	}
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
	composerTop := clampInt(m.composerTop, 2, height-1)
	avail := composerTop - 2 // preserve the session header
	if avail <= 0 {
		return
	}
	// Window the items, never the frame. The same window maps mouse rows
	// back to their original indices, even when scrolling past the first page.
	framed := width >= 30 && avail >= 3
	border := 0
	if framed {
		border = 1
	}
	room := avail - 2*border
	var heading []string
	if room >= 2 {
		heading = append(heading, paint(th, "accent", true, header))
	}
	if room >= 6 {
		heading = append(heading, "")
	}
	limit := room - len(heading)
	first := maxInt(0, minInt(m.paletteSelected+1, len(body))-limit)
	items := body[first:minInt(first+limit, len(body))]
	box := append(heading, items...)
	if framed {
		box = framePaletteBox(th, header, "accent", box, width)
	}
	start := composerTop - len(box)
	if start >= 4 {
		start--
	}
	for i, l := range box {
		lines[start+i] = overlayBgLine(th, l, width)
	}
	if m.paletteCount() > 0 {
		for i := range items {
			m.paletteRowY[start+border+len(heading)+i] = first + i
		}
	}
	boxW := width
	if framed {
		boxW = modalWidthCapped(width, modalPaletteMaxWidth)
	}
	m.paletteBounds = overlayBounds{X: (width - boxW) / 2, Y: start, W: boxW, H: len(box)}
}

func (m *Model) overlayModal(lines []string, width, height int) {
	th := m.cfg.Theme
	var card []string
	avail := modalAvailHeight(height, m.composerTop)
	room := avail - 2 // session header
	if width >= 30 {
		room -= 2 // card borders
	}
	_, vPad := modalPadding(width, height)
	var choices choiceBody
	switch {
	case m.helpOpen:
		card = m.renderHelpOverlay(width, height)
	case m.settings != nil:
		card = m.renderSettingsOverlay(width, height)
	case m.perm != nil:
		choices = m.styledPermissionBody(m.perm, width, room)
		if m.state.View == reducer.ViewDashboard && len(choices.lines) > 0 {
			choices.lines[0] = textutil.Truncate(m.dashboardModalSessionLabel(m.perm.SessionID), maxInt(room-4, 1)) + " · " + choices.lines[0]
		}
		card = frameModal(th, "permission", "needs_input", choices.lines, width, height, m.composerTop)
	case m.ask != nil:
		choices = styledAskBody(*m.ask, width, room, th)
		if m.state.View == reducer.ViewDashboard && len(choices.lines) > 0 {
			choices.lines[0] = textutil.Truncate(m.dashboardModalSessionLabel(m.ask.SessionID), maxInt(room-4, 1)) + " · " + choices.lines[0]
		}
		card = frameModal(th, "Question", "needs_input", choices.lines, width, height, m.composerTop)
	case m.plan != nil:
		choices = styledPlanBody(m.plan, width, room, th)
		card = frameModalWithMax(th, "plan review", "accent", choices.lines, width, height, modalPlanMaxWidth, m.composerTop)
	case m.rewind != nil:
		body := styledRewindBody(m.rewind, width, minInt(height-2, 16), th)
		card = frameModalWithMax(th, "rewind", "accent", body, width, height, modalMaxWidth, m.composerTop)
		m.recordRewindRows(card)
	case m.picker != nil:
		choices.lines, choices.first, choices.count = renderPickerBody(m.picker, width, room, th)
		choices.row = len(choices.lines) - choices.count
		card = frameModalWithMax(th, m.picker.Title, "accent", choices.lines, width, height, modalMaxWidth, m.composerTop)
	case m.historyOpen:
		card = m.renderHistoryOverlay(width, height)
		m.recordHistoryRows(card, width, height)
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
	// Map option rows from the card's actual top border so centering and inner
	// vertical padding never offset mouse click targets.
	bodyY := 0
	for y, l := range card {
		if strings.Contains(ansi.Strip(l), "╭") {
			bodyY = y + 1
			if vPad > 0 && len(choices.lines)+2+2*vPad <= maxInt(avail-2, 1) {
				bodyY += vPad
			}
			break
		}
	}
	for i := 0; i < choices.count && len(choices.lines) <= room; i++ {
		m.modalRowY[bodyY+choices.row+i] = choices.first + i
	}
	if m.settings != nil {
		for bodyIdx, clickID := range m.settingsLineClick {
			m.modalRowY[m.settingsCardBodyStart+bodyIdx] = clickID
		}
	}
	m.modalBounds = boundsFromLines(card, 0, width)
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

func (m *Model) recordHistoryRows(card []string, width, height int) {
	// Derive item screen rows structurally from the selected row's position so
	// truncated long items or substring collisions never break click targets.
	selY := -1
	for y, l := range card {
		if strings.Contains(ansi.Strip(l), selectMarker) {
			selY = y
			break
		}
	}
	if selY < 0 {
		return
	}
	items := m.drafts.History(m.activeSessionID())
	_, vPad := modalPadding(width, height)
	maxRows := maxInt(height-10-2*vPad, 1)
	start := maxInt(0, min(m.historyIndex-maxRows+1, maxInt(len(items)-maxRows, 0)))
	if m.historyIndex < maxRows {
		start = 0
	}
	end := min(start+maxRows, len(items))
	for i := start; i < end; i++ {
		y := selY + (i - m.historyIndex)
		if y >= 0 && y < len(card) {
			m.modalRowY[y] = i
		}
	}
}

func boundsFromLines(lines []string, originY, width int) overlayBounds {
	first, last := -1, -1
	left, right := width, 0
	for i, l := range lines {
		plain := ansi.Strip(l)
		if l != "" {
			if first < 0 {
				first = i
			}
			last = i
			if width < 30 {
				left, right = 0, width
			} else {
				left = minInt(left, len(plain)-len(strings.TrimLeft(plain, " ")))
				right = maxInt(right, textutil.Width(plain))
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
