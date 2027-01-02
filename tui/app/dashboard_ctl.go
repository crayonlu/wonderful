package app

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/dashboard"
	"github.com/crayonlu/wonderful/tui/keybinds"
	"github.com/crayonlu/wonderful/tui/reducer"
)

func (m *Model) dashboardUX() dashboard.UXState {
	ux := dashboard.NewUXState()
	ux.UiState = *m.state
	ux.FocusZone = m.dashFocus
	ux.PeekOpen = m.dashPeek
	ux.PreviewEnabled = m.dashPreview
	ux.SearchActive = m.dashSearch
	ux.Filter = m.dashFilter
	ux.Grouping = m.dashGrouping
	ux.CollapsedGroups = m.dashCollapsed
	ux.ExpandedMore = m.dashExpandedMore
	ux.DeleteArmedID = m.deleteArmedID
	ux.DeleteArmedUntilMS = m.deleteArmedUntil
	ux.SelectedIndex = m.selected
	ux.DetailIndex = m.dashDetailIndex
	ux.Visible = append([]string(nil), m.dashVisible...)
	return ux
}

func (m *Model) saveDashboardUX(ux dashboard.UXState) {
	m.state = &ux.UiState
	m.dashFocus = ux.FocusZone
	m.dashPeek = ux.PeekOpen
	m.dashPreview = ux.PreviewEnabled
	m.dashSearch = ux.SearchActive
	m.dashFilter = ux.Filter
	m.dashGrouping = ux.Grouping
	m.dashCollapsed = ux.CollapsedGroups
	m.dashExpandedMore = ux.ExpandedMore
	m.deleteArmedID = ux.DeleteArmedID
	m.deleteArmedUntil = ux.DeleteArmedUntilMS
	m.selected = ux.SelectedIndex
	m.dashDetailIndex = ux.DetailIndex
	m.dashVisible = append([]string(nil), ux.Visible...)
}

func (m *Model) dashboardOptions() dashboard.DashboardViewOptions {
	return dashboard.DashboardViewOptions{
		Grouping:        m.dashGrouping,
		Filter:          m.dashFilter,
		SearchActive:    m.dashSearch,
		CollapsedGroups: m.dashCollapsed,
		ExpandedMore:    m.dashExpandedMore,
		SelectedIndex:   m.selected,
		PreviewEnabled:  m.dashPreview,
	}
}

func (m *Model) dashboardRows() []dashboard.Row {
	return dashboard.BuildDashboardRows(rosterSlice(m.state), m.dashboardOptions(), m.now().UnixMilli())
}

func firstDashboardEntry(rows []dashboard.Row) string {
	for _, r := range rows {
		if r.Kind == dashboard.RowEntry {
			return r.SessionID
		}
	}
	return ""
}

func (m *Model) selectedDashboardSession() string {
	rows := m.dashboardRows()
	if m.selected >= 0 && m.selected < len(rows) && rows[m.selected].Kind == dashboard.RowEntry {
		return rows[m.selected].SessionID
	}
	return firstDashboardEntry(rows)
}

// hasDashboardSessions reports whether the roster contains any top-level
// dashboard session, regardless of the active search/filter query.
func (m *Model) hasDashboardSessions() bool {
	for _, r := range m.state.Roster {
		if r.SessionID != "" && !r.IsSubagent && r.ParentSessionID == "" {
			return true
		}
	}
	return false
}

// handleDashboardKey implements Grok Build's Dashboard key table (ADR-0012;
// ~/.grok/docs/user-guide/23-dashboard.md#keybindings).
func (m *Model) handleDashboardKey(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	s := k.String()
	if m.dashRenameSID != "" {
		return m.handleDashRenameKey(k)
	}
	// Ctrl+\ toggles back to the attached session view (never quits here).
	if s == "ctrl+\\" || k.Keystroke() == "ctrl+\\" || k.Keystroke() == "ctrl+4" {
		return m.backToSessionFromDashboard()
	}
	if act, ok := m.matchKeybinding(keybinds.TableDashboardFocused, k); ok {
		return m, m.runKeybindAction(act)
	}
	if s == "esc" {
		return m.handleDashEsc()
	}
	// Ctrl+/ toggles live roster search (works regardless of input focus).
	if isCtrlSlash(k) {
		m.closePalette()
		m.dashSearch = !m.dashSearch
		m.dashFocus = dashboard.ZoneList
		return m, nil
	}
	// Dashboard management chords win even when the dispatch input is focused.
	if isCtrlKey(k, "g") {
		return m, m.toggleDashboardGrouping()
	}
	if isCtrlKey(k, "t") {
		return m, m.toggleDashboardPinSelected()
	}
	if isCtrlKey(k, "r") {
		sid, idx := m.dashboardEntryIDForAction()
		if sid != "" {
			m.selected = idx
		}
		m.openDashRename(sid)
		return m, nil
	}
	if isCtrlKey(k, "x") {
		if m.dashSearch {
			return m, nil
		}
		return m.handleDashboardCtrlX()
	}
	if isCtrlPeriod(k) {
		m.openHelp()
		return m, nil
	}
	// Grok: bare "?" opens help when list-focused or the draft is empty.
	if !m.dashSearch && m.dashFocus != dashboard.ZoneDispatch && isHelpKey(k) {
		m.openHelp()
		return m, nil
	}
	// Empty Dashboard (no sessions) keeps quick q quit.
	if !m.dashSearch && m.dashDraft == "" && m.dashFocus != dashboard.ZoneDispatch && s == "q" && !m.hasDashboardSessions() {
		_ = m.Close()
		return m, tea.Quit
	}
	// Search mode (Ctrl+/): typing filters, Enter keeps filter & exits search.
	if m.dashSearch {
		switch s {
		case "enter":
			m.snapDashboardFilterSelection()
			m.dashSearch = false
			m.dashFocus = dashboard.ZoneList
			return m, nil
		case "backspace":
			r := []rune(m.dashFilter)
			if len(r) > 0 {
				m.dashFilter = string(r[:len(r)-1])
			}
			m.selected = -1
			return m, nil
		case "up", "down":
			dir := 1
			if s == "up" {
				dir = -1
			}
			m.moveDashboardSelection(dir)
			return m, nil
		default:
			if text := printable(k); text != "" {
				m.dashFilter += text
				m.selected = -1
			}
			return m, nil
		}
	}

	// Tab toggles focus between overview list and dispatch input (Grok).
	if s == "tab" {
		m.closePalette()
		if m.dashFocus == dashboard.ZoneDispatch {
			m.dashFocus = dashboard.ZoneList
		} else {
			m.dashFocus = dashboard.ZoneDispatch
		}
		return m, nil
	}
	// Only an open completion menu intercepts keys (never plain draft text).
	if m.paletteKind != paletteNone {
		return m.handleDashComposerPaletteKey(k)
	}

	dispatchFocused := m.dashFocus == dashboard.ZoneDispatch
	// Arrows on an empty input move focus to the list (Grok input<->list rule).
	if (s == "up" || s == "down") && (!dispatchFocused || m.dashDraft == "") {
		dir := 1
		if s == "up" {
			dir = -1
		}
		m.dashFocus = dashboard.ZoneList
		m.moveDashboardSelection(dir)
		return m, nil
	}
	// Left/Right on a section header expands / collapses it.
	if (s == "left" || s == "right") && !dispatchFocused {
		if rows := m.dashboardRows(); m.selected >= 0 && m.selected < len(rows) && rows[m.selected].Kind == dashboard.RowSectionHeader {
			m.toggleDashboardGroup(rows[m.selected].Group)
			return m, nil
		}
	}
	if isSubmitKey(k) {
		return m.handleDashboardEnter()
	}
	if m.editDashboardDraftKey(k) {
		return m, nil
	}
	// Printable keys (including '/' and 'n' in Simple mode) focus the dispatch
	// input per Grok's list-focus rule; vim keys stay in list navigation.
	if text := printable(k); text != "" {
		if m.vimMode && m.dashFocus == dashboard.ZoneList {
			switch text {
			case "i":
				m.dashFocus = dashboard.ZoneDispatch
			case "j":
				m.moveDashboardSelection(1)
			case "k":
				m.moveDashboardSelection(-1)
			}
			return m, nil
		}
		m.dashFocus = dashboard.ZoneDispatch
		m.insertDashRune(text)
		return m, m.refreshDashPalette()
	}
	return m, nil
}

func (m *Model) backToSessionFromDashboard() (tea.Model, tea.Cmd) {
	m.closePalette()
	m.dashSearch = false
	m.closeDashRename()
	m.disarmDeleteAll()
	if sid := m.activeSessionID(); sid != "" {
		m.selectSession(sid)
		m.syncSessionState(sid)
		m.promptFocused = true
		m.setView(reducer.ViewSession)
		return m, m.syncSession(sid)
	}
	return m, nil
}

func (m *Model) moveDashboardSelection(delta int) {
	rows := m.dashboardRows()
	var pos []int
	for i, r := range rows {
		if r.Kind == dashboard.RowEntry {
			pos = append(pos, i)
		}
	}
	if len(pos) == 0 {
		m.selected = -1
		return
	}
	cur := -1
	for i, p := range pos {
		if p == m.selected {
			cur = i
			break
		}
	}
	next := 0
	if cur < 0 {
		if delta < 0 {
			next = len(pos) - 1
		}
	} else {
		next = (cur + delta + len(pos)) % len(pos)
	}
	m.selected = pos[next]
}

func (m *Model) handleDashboardEnter() (tea.Model, tea.Cmd) {
	rows := m.dashboardRows()
	// Initial entry to Dashboard leaves focus unset (ZoneActions); Enter then
	// opens the first agent row rather than toggling a section header.
	if m.dashFocus == dashboard.ZoneList && m.selected >= 0 && m.selected < len(rows) {
		r := rows[m.selected]
		if r.Kind == dashboard.RowSectionHeader {
			m.toggleDashboardGroup(r.Group)
			return m, nil
		}
		if r.Kind == dashboard.RowMore {
			m.expandDashboardMore(r.Group)
			return m, nil
		}
		if r.Kind == dashboard.RowEntry {
			sid := r.SessionID
			m.tr.TrackSession(sid)
			m.selectSession(sid)
			m.syncSessionState(sid)
			m.promptFocused = true
			m.dashVisible = make([]string, 0, len(rows))
			for i, row := range rows {
				if row.Kind == dashboard.RowEntry {
					m.dashVisible = append(m.dashVisible, row.SessionID)
					if row.SessionID == sid {
						m.selected = i
					}
				}
			}
			m.dashDetailIndex = 0
			return m, m.syncSession(sid)
		}
	}
	if strings.TrimSpace(m.dashDraft) != "" || m.dashFocus == dashboard.ZoneDispatch {
		return m.submitDashboardComposerDraft()
	}
	if sid := firstDashboardEntry(rows); sid != "" {
		m.tr.TrackSession(sid)
		m.selectSession(sid)
		m.syncSessionState(sid)
		m.promptFocused = true
		return m, m.syncSession(sid)
	}
	return m, m.newSession()
}

func (m *Model) confirmDashboardQuit() (tea.Model, tea.Cmd) {
	now := m.now().UnixMilli()
	if now < m.quitArmedUntil {
		_ = m.Close()
		return m, tea.Quit
	}
	m.quitArmedUntil = now + quitConfirmWindowMS
	m.setNotice("Press Esc again within 1.5s to quit (or Ctrl+C twice)")
	return m, nil
}

func (m *Model) toggleDashboardGroup(group string) {
	if m.dashCollapsed == nil {
		m.dashCollapsed = map[string]bool{}
	}
	cur := group == "inactive"
	if v, ok := m.dashCollapsed[group]; ok {
		cur = v
	}
	m.dashCollapsed[group] = !cur
}

func (m *Model) expandDashboardMore(group string) {
	if group == "" {
		group = "idle"
	}
	if m.dashExpandedMore == nil {
		m.dashExpandedMore = map[string]bool{}
	}
	m.dashExpandedMore[group] = true
}

func (m *Model) dashCursorOf() int {
	r := []rune(m.dashDraft)
	if m.dashCursor < 0 {
		return 0
	}
	if m.dashCursor > len(r) {
		return len(r)
	}
	return m.dashCursor
}

func (m *Model) setDashCursor(pos int) {
	m.dashCursor = clampInt(pos, 0, len([]rune(m.dashDraft)))
}

func (m *Model) setDashDraft(text string) {
	m.dashDraft = text
	m.setDashCursor(len([]rune(text)))
}

func (m *Model) submitDashboardComposerDraft() (tea.Model, tea.Cmd) {
	if handled, cmd := m.submitDashboardSlash(strings.TrimSpace(m.dashDraft)); handled {
		return m, cmd
	}
	if strings.TrimSpace(m.dashDraft) != "" {
		m.pendingPrompt = m.dashDraft
		m.setDashDraft("")
		m.dashFocus = dashboard.ZoneList
		return m, m.newSession()
	}
	return m, nil
}

func (m *Model) toggleDashboardGrouping() tea.Cmd {
	mode := "state"
	if m.dashGrouping == dashboard.GroupByState {
		m.dashGrouping = dashboard.GroupByDir
		mode = "cwd"
	} else {
		m.dashGrouping = dashboard.GroupByState
	}
	m.setNotice("")
	return m.callCmd("_com.wonderful/workspace/grouping", map[string]any{"grouping": mode})
}

func (m *Model) toggleDashboardPinSelected() tea.Cmd {
	sid := m.selectedDashboardSession()
	if sid == "" {
		return nil
	}
	pinned := !m.dashPinned[sid]
	m.dashPinned[sid] = pinned
	if row, ok := m.state.Roster[sid]; ok {
		row.Pinned = pinned
		m.reduce(reducer.RosterChangedMsg{Upserts: []reducer.RosterRow{row}})
	}
	return m.togglePin(sid, pinned)
}

func (m *Model) insertDashRune(text string) {
	if text == "" {
		return
	}
	r := []rune(m.dashDraft)
	pos := m.dashCursorOf()
	ins := []rune(text)
	out := make([]rune, 0, len(r)+len(ins))
	out = append(out, r[:pos]...)
	out = append(out, ins...)
	out = append(out, r[pos:]...)
	m.dashDraft = string(out)
	m.setDashCursor(pos + len(ins))
}

func (m *Model) editDashboardDraftKey(k tea.KeyPressMsg) bool {
	act := resolveKey(keyStroke(k), keyCtxPrompt, m.vimMode)
	switch act {
	case actCursorLeft:
		m.setDashCursor(m.dashCursorOf() - 1)
	case actCursorRight:
		m.setDashCursor(m.dashCursorOf() + 1)
	case actCursorHome:
		m.setDashCursor(0)
	case actCursorEnd:
		m.setDashCursor(len([]rune(m.dashDraft)))
	case actBackspace:
		r := []rune(m.dashDraft)
		pos := m.dashCursorOf()
		if pos <= 0 {
			m.removeLastAttachment("dash")
			return true
		}
		m.dashDraft = string(append([]rune(nil), r[:pos-1]...)) + string(r[pos:])
		m.setDashCursor(pos - 1)
	case actDeleteForward:
		r := []rune(m.dashDraft)
		pos := m.dashCursorOf()
		if pos >= len(r) {
			return true
		}
		m.dashDraft = string(r[:pos]) + string(r[pos+1:])
		m.setDashCursor(pos)
	case actDeleteWord:
		r := []rune(m.dashDraft)
		pos := m.dashCursorOf()
		if pos <= 0 {
			return true
		}
		i := pos
		for i > 0 && (r[i-1] == ' ' || r[i-1] == '\t') {
			i--
		}
		for i > 0 && r[i-1] != ' ' && r[i-1] != '\t' {
			i--
		}
		m.dashDraft = string(r[:i]) + string(r[pos:])
		m.setDashCursor(i)
	case actClearLine:
		r := []rune(m.dashDraft)
		pos := m.dashCursorOf()
		m.dashDraft = string(r[pos:])
		m.setDashCursor(0)
	case actDeleteToEnd:
		r := []rune(m.dashDraft)
		pos := m.dashCursorOf()
		m.dashDraft = string(r[:pos])
		m.setDashCursor(pos)
	default:
		return false
	}
	return true
}

// snapDashboardFilterSelection keeps the cursor on a visible entry after the
// roster filter changes, defaulting to the first match.
func (m *Model) snapDashboardFilterSelection() {
	rows := m.dashboardRows()
	sid := ""
	if m.selected >= 0 && m.selected < len(rows) && rows[m.selected].Kind == dashboard.RowEntry {
		sid = rows[m.selected].SessionID
	}
	first := -1
	for i, r := range rows {
		if r.Kind != dashboard.RowEntry {
			continue
		}
		if first < 0 {
			first = i
		}
		if sid != "" && r.SessionID == sid {
			m.selected = i
			return
		}
	}
	if first >= 0 {
		m.selected = first
		return
	}
	m.selected = -1
}

// highlightDashboardSession selects the active session row (or the first
// entry) so returning from a session never leaves the cursor on a header.
func (m *Model) highlightDashboardSession() {
	rows := m.dashboardRows()
	sid := m.activeSessionID()
	first := -1
	for i, r := range rows {
		if r.Kind != dashboard.RowEntry {
			continue
		}
		if first < 0 {
			first = i
		}
		if sid != "" && r.SessionID == sid {
			m.selected = i
			return
		}
	}
	if first >= 0 {
		m.selected = first
	}
}

// dashboardQuitCommand reports whether a Dashboard search filter or quick
// dispatch draft is the local /quit (or /exit) command rather than a search
// query (0859). Both "quit" (filter text after "/") and "/quit" (draft) match.
func dashboardQuitCommand(filterOrDraft string) bool {
	s := strings.ToLower(strings.TrimSpace(filterOrDraft))
	s = strings.TrimPrefix(s, "/")
	return s == "quit" || s == "exit"
}

// clampDashboardSelectionToEntry keeps m.selected on a visible session row
// after rows are removed by deletion (preferring the nearest entry).
func (m *Model) clampDashboardSelectionToEntry(preferIdx int) {
	rows := m.dashboardRows()
	if len(rows) == 0 {
		m.selected = -1
		return
	}
	for i := preferIdx; i >= 0 && i < len(rows); i-- {
		if rows[i].Kind == dashboard.RowEntry {
			m.selected = i
			return
		}
	}
	for i := 0; i < len(rows); i++ {
		if rows[i].Kind == dashboard.RowEntry {
			m.selected = i
			return
		}
	}
	m.selected = -1
}

func (m *Model) cycleDetailSession(dir int) {
	rows := m.dashboardRows()
	visible := make([]string, 0, len(rows))
	for _, r := range rows {
		if r.Kind == dashboard.RowEntry {
			visible = append(visible, r.SessionID)
		}
	}
	idx := -1
	for i, sid := range visible {
		if sid == m.activeSessionID() {
			idx = i
			break
		}
	}
	ux := m.dashboardUX()
	ux.View = reducer.ViewSession
	ux.Visible = visible
	ux.DetailIndex = idx
	if ux.DetailIndex < 0 {
		ux.DetailIndex = 0
	}
	key := dashboard.KeyPrevSession
	if dir > 0 {
		key = dashboard.KeyNextSession
	}
	next, _ := dashboard.HandleKey(ux, dashboard.KeyEvent{Kind: key}, m.now().UnixMilli())
	m.saveDashboardUX(next)
	m.syncSessionState(m.activeSessionID())
}
