package app

import (
	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/keymap"
	"github.com/crayonlu/wonderful/tui/reducer"
	"github.com/crayonlu/wonderful/tui/subagents"
)

func (m *Model) handleScrollbackKey(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	s := k.String()
	sid := m.activeSessionID()
	sm := m.state.Sessions[sid]

	// Child sessions are read-only: never focus the prompt or submit a prompt.
	if sm != nil && sm.IsChild {
		return m.handleChildDetailKey(k, sid)
	}
	if act, ok := m.matchKeybinding("scrollback_focused", k); ok {
		return m, m.runKeybindAction(act)
	}
	if isHelpKey(k) {
		m.openHelp()
		return m, nil
	}
	// 0869: y copies the last assistant reply while scrollback is focused.
	if s == "y" {
		return m, m.copyLastAssistant(sid)
	}
	// 0878: v opens the latest-block viewer without changing Enter card toggle.
	if s == "v" {
		m.openBlockViewer(sid)
		return m, nil
	}
	// 0881: vim scrollback r toggles raw Markdown; simple mode still inserts r.
	if m.vimMode && s == "r" {
		m.toggleRawMarkdown()
		return m, nil
	}

	// Parent subagent activity cards own Up/Down/Enter when cards are present.
	if sm != nil && len(sm.SubagentIDs) > 0 {
		if act := resolveKey(keyStroke(k), keymap.CtxScrollback, m.vimMode); act == actMoveUp ||
			act == actMoveDown || act == actConfirm {
			return m.handleParentSubagentKey(k, act, sid)
		}
	}
	if m.cycleDetailKey(k) {
		return m, nil
	}

	// 0850: Tab always switches focus to the prompt in both Simple and Vim
	// modes; scrolling tool cards moved to Enter.
	if s == "tab" {
		m.promptFocused = true
		return m, m.refreshPalette(sid)
	}
	act := resolveKey(keyStroke(k), keymap.CtxScrollback, m.vimMode)
	switch act {
	case actCancel:
		if m.subagentSelected >= 0 {
			m.subagentSelected = -1
			return m, nil
		}
		m.promptFocused = false
		m.closePalette()
		m.setView(reducer.ViewDashboard)
		m.highlightDashboardSession()
		if m.isWorking(sid) {
			m.setNotice("Ctrl+C or Ctrl+X to interrupt")
		}
	case actFocusPrompt, actFocusPromptAndInsert:
		m.promptFocused = true
		if act == actFocusPromptAndInsert {
			m.insertRune(sid, printable(k))
		}
		return m, m.refreshPalette(sid)
	case actConfirm:
		m.toggleToolCard(sid)
	case actFold:
		m.foldToolCard(sid, false)
	case actExpand:
		m.foldToolCard(sid, true)
	case actMoveUp, actPrevTurn, actPageUp, actHalfPageUp, actTop:
		m.scrollSession(sid, act)
	case actMoveDown, actNextTurn, actPageDown, actHalfPageDown, actBottom:
		m.scrollSession(sid, act)
	}
	return m, nil
}

func moveCardSelection(ids []string, current, dir int) int {
	if len(ids) == 0 {
		return -1
	}
	if current < 0 {
		if dir > 0 {
			return 0
		}
		return len(ids) - 1
	}
	n := current + dir
	if n < 0 {
		n = 0
	}
	if n >= len(ids) {
		n = len(ids) - 1
	}
	return n
}

func (m *Model) handleParentSubagentKey(_ tea.KeyPressMsg, act keyAction, sid string) (tea.Model, tea.Cmd) {
	sm := m.state.Sessions[sid]
	if sm == nil || len(sm.SubagentIDs) == 0 {
		return m, nil
	}
	switch act {
	case actMoveUp:
		m.subagentSelected = moveCardSelection(sm.SubagentIDs, m.subagentSelected, -1)
	case actMoveDown:
		m.subagentSelected = moveCardSelection(sm.SubagentIDs, m.subagentSelected, +1)
	case actConfirm:
		if m.subagentSelected >= 0 && m.subagentSelected < len(sm.SubagentIDs) {
			childID := sm.SubagentIDs[m.subagentSelected]
			m.selectSession(childID)
			m.syncSessionState(childID)
			m.subagentSelected = -1
			return m, nil
		}
		m.promptFocused = true
		return m, m.refreshPalette(sid)
	}
	return m, nil
}

func (m *Model) handleChildDetailKey(k tea.KeyPressMsg, sid string) (tea.Model, tea.Cmd) {
	s := k.String()
	sm := m.state.Sessions[sid]
	switch s {
	case "esc", "backspace":
		if parent := subagents.Back(sm); parent != "" {
			m.selectSession(parent)
			m.scrollTop = 0
			m.followTail = true
			m.subagentSelected = -1
			m.closePalette()
			return m, nil
		}
		m.setView(reducer.ViewDashboard)
		m.highlightDashboardSession()
	case "ctrl+x":
		var parent *reducer.SessionModel
		if sm != nil {
			parent = m.state.Sessions[sm.ParentSessionID]
		}
		if action, ok := subagents.Cancel(parent, sid); ok {
			return m, m.callCmd("session/cancel", map[string]any{"sessionId": action.SessionID})
		}
	case "up":
		m.scrollSession(sid, actMoveUp)
	case "down":
		m.scrollSession(sid, actMoveDown)
	case "pgup":
		m.scrollSession(sid, actPageUp)
	case "pgdown":
		m.scrollSession(sid, actPageDown)
	}
	// Printable runes and Enter are strictly ignored on read-only children.
	return m, nil
}

// cycleDetailKey wires dashboard [ / ] cycling inside the session detail view.
func (m *Model) cycleDetailKey(k tea.KeyPressMsg) bool {
	switch k.String() {
	case "[":
		m.cycleDetailSession(-1)
		return true
	case "]":
		m.cycleDetailSession(+1)
		return true
	}
	return false
}
