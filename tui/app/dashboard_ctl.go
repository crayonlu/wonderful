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

// handleDashboardKey drives the pure dashboard.HandleKey state machine (0823)
// from a bubbletea key press.
func (m *Model) handleDashboardKey(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	s := k.String()
	if s == "ctrl+\\" || k.Keystroke() == "ctrl+\\" {
		// Ctrl+\ is session -> dashboard navigation; never quit from Dashboard.
		return m, nil
	}
	if act, ok := m.matchKeybinding(keybinds.TableDashboardFocused, k); ok {
		return m, m.runKeybindAction(act)
	}
	if s == "ctrl+o" {
		// Expand collapsed inactive/idle groups (mouse users can also click headers).
		m.dashExpandedMore["idle"] = true
		if m.dashCollapsed == nil {
			m.dashCollapsed = map[string]bool{}
		}
		for g := range m.dashCollapsed {
			m.dashCollapsed[g] = false
		}
		m.dashCollapsed["inactive"] = false
		return m, nil
	}
	empty := !m.hasDashboardSessions()
	// On an empty dashboard, q exits cleanly; quick prompt dispatch requires a
	// live session, so standalone PTY startup/quit does not need the Esc ladder.
	if !m.dashSearch && m.dashDraft == "" && s == "q" && empty {
		_ = m.Close()
		return m, tea.Quit
	}
	if !m.dashSearch && m.dashDraft == "" && isHelpKey(k) {
		m.openHelp()
		return m, nil
	}
	if s == "esc" && (m.deleteArmedID != "" || m.deleteSlashArmedSID != "" || m.dashDeleteMsg != "") {
		m.disarmDeleteAll()
		m.setNotice("")
		return m, nil
	}
	// Forward-Delete (KeyDelete, Mac fn+Delete) always acts on the selected
	// session row, never swallowed by draft editing in the bottom composer.
	if s == "delete" && !m.dashSearch {
		return m.handleDashboardDeleteKey()
	}
	// On an empty dashboard or when the user explicitly focused the dashboard
	// composer (e.g. by clicking it), typing drafts a task in the bottom box
	// and Enter creates a new session and submits it.
	dispatchFocused := m.dashFocus == dashboard.ZoneDispatch
	if !m.dashSearch && (empty || dispatchFocused || m.dashDraft != "") {
		if m.editDashboardDraftKey(k) {
			if m.dashDraft != "" {
				m.dashFocus = dashboard.ZoneDispatch
			}
			return m, m.refreshDashPalette()
		}
		switch {
		case s == "esc":
			// Zero-friction Dashboard contract (tested): Esc clears composer draft.
			m.closePalette()
			if m.dashDraft != "" {
				m.setDashDraft("")
			}
			m.dashFocus = dashboard.ZoneList
			return m, nil
		case m.multilineDefault && (isShiftEnter(k) || isAltEnterKey(k)):
			return m.submitDashboardComposerDraft()
		case m.multilineDefault && isSubmitKey(k):
			m.insertDashRune("\n")
			return m, m.refreshDashPalette()
		case isSubmitKey(k):
			return m.submitDashboardComposerDraft()
		default:
			text := printable(k)
			if text != "" && (dispatchFocused || m.dashDraft != "" || (text != "n" && text != "q" && text != "?")) {
				m.insertDashRune(text)
				m.dashFocus = dashboard.ZoneDispatch
				return m, m.refreshDashPalette()
			}
		}
	}
	// 0840: n always starts a new session on the dashboard (empty or not).
	if !m.dashSearch && m.dashDraft == "" && (s == "n" || printable(k) == "n") {
		return m, m.newSession()
	}
	if !m.dashSearch && s == "tab" {
		m.dashPeek = !m.dashPeek
		return m, nil
	}
	if s == "ctrl+g" {
		return m, m.toggleDashboardGrouping()
	}
	if s == "ctrl+t" {
		return m, m.toggleDashboardPinSelected()
	}
	if s == "/" && !m.dashSearch {
		m.dashSearch = true
		if m.dashFilter != "" {
			m.dashFilter = ""
			m.selected = -1
		}
		m.deleteArmedID = ""
		m.deleteArmedUntil = 0
		m.dashFocus = dashboard.ZoneList
		return m, nil
	}
	if m.dashSearch {
		ks := keyStroke(k)
		switch {
		case s == "backspace" || ks.Key == "backspace":
			m.deleteArmedID = ""
			m.deleteArmedUntil = 0
			r := []rune(m.dashFilter)
			if len(r) > 0 {
				m.dashFilter = string(r[:len(r)-1])
				m.selected = -1
			}
			return m, nil
		case s == "delete" || ks.Key == "delete":
			m.deleteArmedID = ""
			m.deleteArmedUntil = 0
			return m, nil
		}
	}
	// 0859: /quit and /exit are local quit commands even on the Dashboard,
	// where "/" otherwise opens roster search (0823).
	if m.dashSearch && isSubmitKey(k) && dashboardQuitCommand(m.dashFilter) {
		_ = m.Close()
		return m, tea.Quit
	}

	act := resolveKey(keyStroke(k), keyCtxDashboard, m.vimMode)
	if act == actInsertRune {
		text := printable(k)
		if text == "" {
			return m, nil
		}
		if m.dashSearch {
			m.dashFilter += text
			m.selected = -1
			return m, nil
		}
		// Quick dispatch: typing on the dashboard focuses the session prompt
		// and inserts the rune, then Enter submits it.
		sid := m.selectedDashboardSession()
		if sid == "" {
			return m, nil
		}
		m.selectSession(sid)
		m.syncSessionState(sid)
		m.setDraft(sid, m.draftOf(sid)+text)
		return m, m.refreshPalette(sid)
	}
	if act == actDashboardNew {
		return m, m.newSession()
	}
	if act == actRedraw {
		return m, nil
	}
	if m.dashSearch && (act == actConfirm || isSubmitKey(k)) {
		m.snapDashboardFilterSelection()
		act = actConfirm
	}
	// Enter on a section header (or before any row is selected: m.selected
	// starts at 0 where rows[0] is a header, or at -1) opens the first entry.
	if act == actConfirm && !m.dashSearch {
		rows := m.dashboardRows()
		if m.selected < 0 || m.selected >= len(rows) ||
			(rows[m.selected].Kind != dashboard.RowEntry && rows[m.selected].Kind != dashboard.RowMore) {
			sid := firstDashboardEntry(rows)
			if sid == "" {
				return m, nil
			}
			m.tr.TrackSession(sid)
			m.selectSession(sid)
			m.syncSessionState(sid)
			m.promptFocused = true
			m.dashVisible = make([]string, 0, len(rows))
			for i, r := range rows {
				if r.Kind == dashboard.RowEntry {
					m.dashVisible = append(m.dashVisible, r.SessionID)
					if r.SessionID == sid {
						m.selected = i
					}
				}
			}
			m.dashDetailIndex = 0
			return m, m.syncSession(sid)
		}
	}

	key, ok := dashboardKeyEvent(s, act, m.selectedDashboardSession(), m.state, m.dashSearch)
	if !ok {
		return m, nil
	}
	ux := m.dashboardUX()
	ux.Filter = m.dashFilter
	prevView := m.state.View
	wasSearch := m.dashSearch
	next, effects := dashboard.HandleKey(ux, key, m.now().UnixMilli())
	m.saveDashboardUX(next)
	var cmds []tea.Cmd
	if prevView == reducer.ViewDashboard && m.state.View == reducer.ViewSession {
		if wasSearch {
			m.dashSearch = false
		}
		sid := m.activeSessionID()
		m.promptFocused = true
		m.syncSessionState(sid)
		cmds = append(cmds, m.syncSession(sid))
	}
	for _, eff := range effects {
		switch e := eff.(type) {
		case dashboard.SendSessionCancel:
			cmds = append(cmds, m.cancelSession(e.SessionID))
		case dashboard.SendSessionDelete:
			cmds = append(cmds, m.deleteSession(e.SessionID))
		case dashboard.SendPrompt:
			m.setDraft(e.SessionID, e.Text)
			cmds = append(cmds, m.submitPrompt(e.SessionID))
		case dashboard.SendSetTitle:
			cmds = append(cmds, m.callCmd("session/set_title", map[string]any{
				"sessionId": e.SessionID, "title": e.Title,
			}))
		case dashboard.SendPin:
			m.dashPinned[e.SessionID] = e.Pinned
			cmds = append(cmds, m.togglePin(e.SessionID, e.Pinned))
		case dashboard.QuitUI:
			return m.confirmDashboardQuit()
		}
	}
	return m, tea.Batch(cmds...)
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

// handleDashboardDeleteKey arms a deletion of the highlighted session
// row (falling back to the first visible entry when no specific row is selected).
func (m *Model) handleDashboardDeleteKey() (tea.Model, tea.Cmd) {
	rows := m.dashboardRows()
	idx := -1
	if m.selected >= 0 && m.selected < len(rows) && rows[m.selected].Kind == dashboard.RowEntry {
		idx = m.selected
	} else {
		for i, r := range rows {
			if r.Kind == dashboard.RowEntry {
				idx = i
				break
			}
		}
	}
	if idx < 0 {
		m.disarmDeleteAll()
		return m, nil
	}
	sid := rows[idx].SessionID
	m.selected = idx
	m.dashFocus = dashboard.ZoneList
	m.closePalette()
	now := m.now().UnixMilli()
	if m.sessionDeleteBusy(sid) {
		m.disarmDeleteAll()
		m.dashDeleteMsg = `Cannot delete "` + m.sessionTitleOrID(sid) + `" while working — press Ctrl+X to stop the turn first`
		m.dashDeleteMsgUntil = now + 5000
		return m, nil
	}
	if m.deleteArmedID == sid && m.deleteArmedUntil > now {
		m.disarmDeleteAll()
		return m, m.deleteSession(sid)
	}
	m.disarmDeleteSlash()
	m.dashDeleteMsg = ""
	m.deleteArmedID = sid
	m.deleteArmedUntil = now + 2000
	return m, nil
}

func dashboardKeyEvent(s string, act keyAction, sid string, st *reducer.UiState, searchActive bool) (dashboard.KeyEvent, bool) {
	if s == "delete" {
		if searchActive {
			return dashboard.KeyEvent{}, false
		}
		if row, ok := st.Roster[sid]; ok && row.Activity == "working" {
			return dashboard.KeyEvent{}, false
		}
		// Only Delete arms deletion so the "Press Delete again" banner matches
		// the key to press. Backspace never deletes session rows.
		return dashboard.KeyEvent{Kind: dashboard.KeyCtrlX}, true
	}
	switch act {
	case actQuit:
		return dashboard.KeyEvent{Kind: dashboard.KeyCtrlBackslash}, true
	case actCancel:
		return dashboard.KeyEvent{Kind: dashboard.KeyEsc}, true
	case actMoveUp:
		return dashboard.KeyEvent{Kind: dashboard.KeyUp}, true
	case actMoveDown:
		return dashboard.KeyEvent{Kind: dashboard.KeyDown}, true
	case actConfirm:
		return dashboard.KeyEvent{Kind: dashboard.KeyEnter}, true
	case actDashboardCancel:
		// Ctrl+X cancels a running turn only; never arms delete on idle rows.
		if row, ok := st.Roster[sid]; ok && row.Activity == "working" {
			return dashboard.KeyEvent{Kind: dashboard.KeyCtrlX}, true
		}
		return dashboard.KeyEvent{}, false
	case actPrevTurn:
		return dashboard.KeyEvent{Kind: dashboard.KeyPrevSession}, true
	case actNextTurn:
		return dashboard.KeyEvent{Kind: dashboard.KeyNextSession}, true
	}
	if strings.HasPrefix(s, "ctrl+") {
		return dashboard.KeyEvent{}, false
	}
	return dashboard.KeyEvent{}, false
}

// cycleDetailSession moves through the visible dashboard entries in detail view
// using the pure dashboard cycle reducer.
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
