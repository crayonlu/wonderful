package app

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/dashboard"
	"github.com/crayonlu/wonderful/tui/reducer"
)

// Grok Build keybinding alignment helpers (ADR-0012). Sources:
// ~/.grok/docs/user-guide/03-keyboard-shortcuts.md and 23-dashboard.md.

// isCtrlSlash matches Grok's Ctrl+/ search chord in both Kitty-protocol terminals
// (ctrl+/) and legacy terminals (where 0x1f decodes as ctrl+_, or Ctrl+7).
func isCtrlSlash(k tea.KeyPressMsg) bool {
	if k.Mod&tea.ModCtrl == 0 {
		return false
	}
	switch k.Keystroke() {
	case "ctrl+/", "ctrl+_", "ctrl+7":
		return true
	}
	switch k.String() {
	case "ctrl+/", "ctrl+_", "ctrl+7":
		return true
	}
	return false
}

func isCtrlPeriod(k tea.KeyPressMsg) bool {
	return isCtrlKey(k, ".") || (k.Mod&tea.ModCtrl != 0 && k.Code == '.')
}

// handleGrokGlobalKeys handles Grok's non-modal global chords: Ctrl+N (double
// press within 1s -> new session) and Ctrl+Q (double press within 1s -> quit).
// Returns handled=false when the chord is not claimed.
func (m *Model) handleGrokGlobalKeys(k tea.KeyPressMsg) (bool, tea.Model, tea.Cmd) {
	now := m.now().UnixMilli()
	if isCtrlKey(k, "q") {
		if now < m.quitKeyArmedUntil {
			_ = m.Close()
			return true, m, tea.Quit
		}
		m.quitKeyArmedUntil = now + 1000
		m.setNotice("Press Ctrl+Q again within 1s to quit")
		return true, m, nil
	}
	if isCtrlKey(k, "n") {
		// Empty Dashboard (no sessions yet): new is frictionless, single press.
		if m.state.View == reducer.ViewDashboard && !m.hasDashboardSessions() {
			m.newKeyArmedUntil = 0
			m.promptFocused = false
			m.dashFocus = dashboard.ZoneList
			m.setView(reducer.ViewDashboard)
			return true, m, m.newSession()
		}
		if now < m.newKeyArmedUntil {
			m.newKeyArmedUntil = 0
			m.setNotice("")
			m.promptFocused = false
			m.dashFocus = dashboard.ZoneList
			m.setView(reducer.ViewDashboard)
			return true, m, m.newSession()
		}
		m.newKeyArmedUntil = now + 1000
		m.setNotice("Press Ctrl+N again within 1s to create a new session")
		return true, m, nil
	}
	return false, m, nil
}

// archiveSessionCmd persists the archive flag on the server (keeping history on
// disk) and optimistically hides the row locally.
func (m *Model) archiveSessionCmd(sid string) tea.Cmd {
	if sid == "" {
		return nil
	}
	m.disarmDeleteAll()
	m.setNotice("")
	m.setLocalArchived(sid, true)
	return func() tea.Msg {
		ctx, cancel := callCtx()
		defer cancel()
		err := m.tr.Call(ctx, "_com.wonderful/workspace/archive", map[string]any{
			"sessionId": sid, "archived": true,
		}, nil)
		return actionDoneMsg{method: "_com.wonderful/workspace/archive", sessionID: sid, err: err}
	}
}

func (m *Model) setLocalArchived(sid string, archived bool) {
	next := *m.state
	next.Roster = make(map[string]reducer.RosterRow, len(m.state.Roster))
	for k, row := range m.state.Roster {
		if k == sid {
			row.Archived = archived
		}
		next.Roster[k] = row
	}
	m.state = &next
	m.clampDashboardSelectionToEntry(m.selected)
}

// dashboardEntryIDForAction resolves the selected session row on Dashboard
// (falls back to the first visible session row when nothing specific is selected).
func (m *Model) dashboardEntryIDForAction() (string, int) {
	rows := m.dashboardRows()
	if m.selected >= 0 && m.selected < len(rows) && rows[m.selected].Kind == dashboard.RowEntry {
		return rows[m.selected].SessionID, m.selected
	}
	for i, r := range rows {
		if r.Kind == dashboard.RowEntry {
			return r.SessionID, i
		}
	}
	return "", -1
}

// handleDashboardCtrlX implements Grok's Dashboard Ctrl+X:
// working row -> cancel its turn; idle/inactive row -> press twice within 2s to
// archive (history kept, /resume reopens it).
func (m *Model) handleDashboardCtrlX() (tea.Model, tea.Cmd) {
	sid, idx := m.dashboardEntryIDForAction()
	if sid == "" || idx < 0 {
		m.disarmDeleteAll()
		return m, nil
	}
	m.selected = idx
	m.dashFocus = dashboard.ZoneList
	m.closePalette()
	row := m.state.Roster[sid]
	if row.Activity == "working" || row.Activity == "needs_input" {
		m.disarmDeleteAll()
		m.setNotice("Cancelling turn on " + m.sessionTitleOrID(sid))
		return m, m.cancelSession(sid)
	}
	now := m.now().UnixMilli()
	if m.deleteArmedID == sid && m.deleteArmedUntil > now {
		return m, m.archiveSessionCmd(sid)
	}
	m.disarmDeleteAll()
	m.deleteArmedID = sid
	m.deleteArmedUntil = now + 2000
	return m, nil
}

// openDashRename starts renaming sid (Ctrl+R on Dashboard, per Grok).
func (m *Model) openDashRename(sid string) {
	if sid == "" {
		m.setNotice("Select a session row to rename")
		return
	}
	m.disarmDeleteAll()
	m.closePalette()
	m.dashSearch = false
	m.dashDraft = ""
	m.setDashDraft("")
	title := ""
	if row, ok := m.state.Roster[sid]; ok {
		title = row.Title
	}
	m.dashRenameSID = sid
	m.dashRenameText = title
	m.dashRenamePos = len([]rune(title))
	m.dashFocus = dashboard.ZoneDispatch
}

func (m *Model) closeDashRename() {
	m.dashRenameSID = ""
	m.dashRenameText = ""
	m.dashRenamePos = 0
}

func (m *Model) handleDashRenameKey(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	sid := m.dashRenameSID
	r := []rune(m.dashRenameText)
	switch k.String() {
	case "esc":
		m.closeDashRename()
		m.dashFocus = dashboard.ZoneList
		m.setNotice("")
		return m, nil
	case "enter":
		title := strings.TrimSpace(m.dashRenameText)
		m.closeDashRename()
		m.dashFocus = dashboard.ZoneList
		if title == "" {
			return m, nil
		}
		m.setLocalTitle(sid, title)
		return m, m.callCmd("session/set_title", map[string]any{"sessionId": sid, "title": title})
	case "backspace":
		if m.dashRenamePos > 0 {
			m.dashRenameText = string(r[:m.dashRenamePos-1]) + string(r[m.dashRenamePos:])
			m.dashRenamePos--
		}
	case "delete":
		if m.dashRenamePos < len(r) {
			m.dashRenameText = string(r[:m.dashRenamePos]) + string(r[m.dashRenamePos+1:])
		}
	case "left", "ctrl+b":
		if m.dashRenamePos > 0 {
			m.dashRenamePos--
		}
	case "right", "ctrl+f":
		if m.dashRenamePos < len(r) {
			m.dashRenamePos++
		}
	case "home", "ctrl+a":
		m.dashRenamePos = 0
	case "end", "ctrl+e":
		m.dashRenamePos = len(r)
	case "ctrl+u":
		m.dashRenameText = string(r[m.dashRenamePos:])
		m.dashRenamePos = 0
	case "ctrl+w":
		start := m.dashRenamePos
		for start > 0 && r[start-1] == ' ' {
			start--
		}
		for start > 0 && r[start-1] != ' ' {
			start--
		}
		m.dashRenameText = string(r[:start]) + string(r[m.dashRenamePos:])
		m.dashRenamePos = start
	default:
		if text := printable(k); text != "" {
			nr := []rune(text)
			out := make([]rune, 0, len(r)+len(nr))
			out = append(out, r[:m.dashRenamePos]...)
			out = append(out, nr...)
			out = append(out, r[m.dashRenamePos:]...)
			m.dashRenameText = string(out)
			m.dashRenamePos += len(nr)
		}
	}
	return m, nil
}

func (m *Model) setLocalTitle(sid, title string) {
	next := *m.state
	next.Roster = make(map[string]reducer.RosterRow, len(m.state.Roster))
	for k, row := range m.state.Roster {
		if k == sid {
			row.Title = title
		}
		next.Roster[k] = row
	}
	m.state = &next
	m.setNotice("Renamed session to " + title)
}

// handleDashEsc implements Grok's Dashboard Esc ladder:
// cancel search -> clear filter -> unfocus input (draft kept) -> unselect -> exit/back.
func (m *Model) handleDashEsc() (tea.Model, tea.Cmd) {
	if m.dashRenameSID != "" {
		m.closeDashRename()
		m.dashFocus = dashboard.ZoneList
		return m, nil
	}
	m.closePalette()
	if m.deleteArmedID != "" || m.deleteSlashArmedSID != "" || m.dashDeleteMsg != "" {
		m.disarmDeleteAll()
		m.setNotice("")
		return m, nil
	}
	if m.dashSearch {
		m.dashSearch = false
		m.dashFilter = ""
		m.dashFocus = dashboard.ZoneList
		return m, nil
	}
	if m.dashFilter != "" {
		prevSID := ""
		rows := m.dashboardRows()
		if m.selected >= 0 && m.selected < len(rows) {
			prevSID = rows[m.selected].SessionID
		}
		m.dashFilter = ""
		m.dashFocus = dashboard.ZoneList
		if prevSID != "" {
			for i, r := range m.dashboardRows() {
				if r.Kind == dashboard.RowEntry && r.SessionID == prevSID {
					m.selected = i
					break
				}
			}
		}
		return m, nil
	}
	if m.dashFocus == dashboard.ZoneDispatch {
		// Grok: Esc never clears a typed dispatch draft; unfocus back to list.
		m.dashFocus = dashboard.ZoneList
		return m, nil
	}
	if m.selected >= 0 {
		m.selected = -1
		return m, nil
	}
	// Bottom rung: back to the attached session view if there is one.
	if sid := m.activeSessionID(); sid != "" {
		m.selectSession(sid)
		m.syncSessionState(sid)
		m.promptFocused = true
		m.setView(reducer.ViewSession)
		return m, m.syncSession(sid)
	}
	return m.confirmDashboardQuit()
}
