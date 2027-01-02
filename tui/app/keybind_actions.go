package app

import (
	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/reducer"
)

// matchKeybinding checks the user's custom keybindings table for a chord.
func (m *Model) matchKeybinding(table string, k tea.KeyPressMsg) (string, bool) {
	return m.keybinds.Match(table, k, m.vimMode)
}

func (m *Model) runKeybindAction(action string) tea.Cmd {
	sid := m.activeSessionID()
	switch action {
	case "open_dashboard":
		if m.state.View == reducer.ViewSession {
			m.promptFocused = false
			m.promptVimNormal = false
			m.closePalette()
			m.setView(reducer.ViewDashboard)
			m.highlightDashboardSession()
		}
	case "model_picker":
		return m.openModelPicker(sid)
	case "copy_last_reply":
		return m.copyLastAssistant(sid)
	case "toggle_expand_all":
		return m.toggleAllCards()
	case "expand_all_thinking":
		return m.toggleThinkingCards()
	case "open_block_viewer":
		m.openBlockViewer(sid)
	case "toggle_raw":
		m.toggleRawMarkdown()
	case "toggle_queue":
		m.toggleQueuePane(sid)
	case "toggle_tasks":
		m.toggleTodosPane()
	case "open_rewind":
		return m.openRewind(sid)
	case "open_help", "dashboard_shortcuts_help":
		m.openHelp()
	case "open_settings":
		m.openSettings("")
	case "goto_top":
		m.scrollSession(sid, actTop)
	case "goto_bottom":
		m.scrollSession(sid, actBottom)
	case "half_page_up":
		m.scrollSession(sid, actHalfPageUp)
	case "half_page_down":
		m.scrollSession(sid, actHalfPageDown)
	case "scroll_up":
		m.scrollSessionLines(sid, -1)
	case "scroll_down":
		m.scrollSessionLines(sid, 1)
	case "next_turn":
		m.scrollSession(sid, actNextTurn)
	case "prev_turn":
		m.scrollSession(sid, actPrevTurn)
	case "toggle_fold":
		m.toggleToolCard(sid)
	case "collapse":
		m.foldToolCard(sid, false)
	case "expand":
		m.foldToolCard(sid, true)
	case "dashboard_toggle_pin":
		return m.toggleDashboardPinSelected()
	case "dashboard_toggle_grouping":
		return m.toggleDashboardGrouping()
	case "dashboard_stop":
		return m.interruptWorkingTurn(m.selectedDashboardSession())
	}
	return nil
}
