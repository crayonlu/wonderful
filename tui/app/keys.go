package app

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/keymap"
	"github.com/crayonlu/wonderful/tui/reducer"
	"github.com/crayonlu/wonderful/tui/subagents"
	"github.com/crayonlu/wonderful/tui/transcript"
)

// handleKey routes key presses through the focus-layer keymap (0828 §3.3).
func (m *Model) handleKey(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if isCtrlKey(k, "c") {
		return m, m.handleSafeCtrlC()
	}
	if m.helpOpen {
		if isHelpKey(k) || k.String() == "esc" || k.String() == "enter" {
			m.closeHelp()
		}
		return m, nil
	}
	if m.perm != nil {
		return m, m.handlePermissionKey(k)
	}
	if m.ask != nil {
		return m, m.handleAskKey(k)
	}
	if m.plan != nil {
		return m, m.handlePlanKey(k)
	}
	if m.rewind != nil {
		return m, m.handleRewindKey(k)
	}
	if m.picker != nil {
		return m, m.handlePickerKey(k)
	}
	if m.searchActive {
		return m, m.handleSearchKey(k)
	}
	// 0842: Ctrl+O expands/collapses every tool & thinking card; Ctrl+F opens
	// the inline transcript search bar. Both are session-view chords.
	if isCtrlKey(k, "o") && m.state.View == reducer.ViewSession {
		return m, m.toggleAllCards()
	}
	if isCtrlKey(k, "f") && m.state.View == reducer.ViewSession {
		m.openSearch()
		return m, nil
	}
	// 0836: Ctrl+X interrupts a working parent turn from either CtxPrompt or
	// CtxScrollback. Child sessions keep their capability-gated cancel path.
	if isCtrlKey(k, "x") && m.state.View == reducer.ViewSession &&
		m.isWorking(m.activeSessionID()) {
		return m, m.interruptWorkingTurn(m.activeSessionID())
	}
	switch m.focusContext() {
	case keymap.CtxAutocomplete:
		return m.handleAutocompleteKey(k)
	case keymap.CtxDashboard:
		return m.handleDashboardKey(k)
	case keymap.CtxPrompt:
		return m.handlePromptKey(k)
	default:
		return m.handleScrollbackKey(k)
	}
}

func (m *Model) handleAutocompleteKey(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	sid := m.activeSessionID()
	act := resolveKey(keyStroke(k), keymap.CtxAutocomplete, m.vimMode)
	n := len(m.palette)
	if m.paletteKind == paletteAt {
		n = len(m.atCands)
	}
	if m.paletteKind == paletteArg && m.argBox != nil {
		n = len(m.argBox.filtered())
	}
	switch act {
	case actMoveUp:
		if n > 0 {
			m.paletteSelected = (m.paletteSelected - 1 + n) % n
		}
	case actMoveDown:
		if n > 0 {
			m.paletteSelected = (m.paletteSelected + 1) % n
		}
	case actComplete, actTab, actConfirm:
		return m, m.applyPalette(sid, k.String() == "enter")
	case actCancel:
		m.closePalette()
	default:
		if m.editPromptKey(sid, k, act) {
			return m, m.refreshPalette(sid)
		}
	}
	return m, nil
}

func (m *Model) handlePromptKey(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	sid := m.activeSessionID()
	// 0836: Ctrl+J queues a follow-up while a parent turn is working.
	if isCtrlKey(k, "j") && m.isWorking(sid) && strings.TrimSpace(m.draftOf(sid)) != "" {
		text := strings.TrimSpace(m.draftOf(sid))
		m.consumeDraft(sid)
		m.closePalette()
		return m, m.queueFollowUp(sid, text)
	}
	if m.draftOf(sid) == "" && m.cycleDetailKey(k) {
		return m, nil
	}
	// Parent subagent cards can be selected directly from an empty prompt.
	if sm := m.state.Sessions[sid]; sm != nil && len(sm.SubagentIDs) > 0 && m.draftOf(sid) == "" {
		switch k.String() {
		case "up", "down":
			act := actMoveDown
			if k.String() == "up" {
				act = actMoveUp
			}
			_, cmd := m.handleParentSubagentKey(k, act, sid)
			return m, cmd
		case "enter":
			if m.subagentSelected >= 0 {
				_, cmd := m.handleParentSubagentKey(k, actConfirm, sid)
				return m, cmd
			}
		}
	}
	act := resolveKey(keyStroke(k), keymap.CtxPrompt, m.vimMode)
	switch act {
	case actSubmit:
		return m, m.submitPrompt(sid)
	case actMoveUp:
		if text, ok := m.drafts.HistoryPrev(sid); ok {
			m.setDraftFromHistory(sid, text)
			return m, m.refreshPalette(sid)
		}
	case actMoveDown:
		if text, ok := m.drafts.HistoryNext(sid); ok {
			m.setDraftFromHistory(sid, text)
			return m, m.refreshPalette(sid)
		}
	case actCancel:
		// Esc unfocuses the prompt to CtxScrollback without clearing the draft.
		m.promptFocused = false
		m.closePalette()
	default:
		if m.editPromptKey(sid, k, act) {
			return m, m.refreshPalette(sid)
		}
	}
	return m, nil
}

func (m *Model) insertRune(sid, text string) { m.insertRuneAt(sid, text) }

func (m *Model) backspaceDraft(sid string) { m.backspaceAt(sid) }

func (m *Model) handleScrollbackKey(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	s := k.String()
	sid := m.activeSessionID()
	sm := m.state.Sessions[sid]

	// Child sessions are read-only: never focus the prompt or submit a prompt.
	if sm != nil && sm.IsChild {
		return m.handleChildDetailKey(k, sid)
	}
	if isHelpKey(k) {
		m.openHelp()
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

	if s == "tab" {
		if !m.vimMode {
			m.toggleToolCard(sid)
			return m, nil
		}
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
	case actFocusPrompt, actFocusPromptAndInsert, actConfirm:
		m.promptFocused = true
		if act == actFocusPromptAndInsert {
			m.insertRune(sid, printable(k))
		}
		return m, m.refreshPalette(sid)
	case actMoveUp, actPrevTurn, actPageUp, actTop:
		m.scrollSession(sid, act)
	case actMoveDown, actNextTurn, actPageDown, actBottom:
		m.scrollSession(sid, act)
	case actFold, actExpand:
		m.toggleToolCard(sid)
	}
	return m, nil
}

func (m *Model) scrollSession(sid string, act keyAction) {
	sm := m.state.Sessions[sid]
	if sm == nil {
		return
	}
	body := clampInt(m.size.Height-3, 1, maxHeight)
	total := transcript.EstimateTotalHeight(sm, clampInt(m.size.Width, minWidth, maxWidth), m.cache)
	maxTop := maxInt(total-body, 0)
	top := m.scrollTop
	follow := m.followTail
	switch act {
	case actMoveUp:
		top, follow = top-1, false
	case actMoveDown:
		top, follow = top+1, true
	case actPrevTurn:
		top, follow = top-5, false
	case actNextTurn:
		top, follow = top+5, true
	case actPageUp:
		top, follow = top-body, false
	case actPageDown:
		top, follow = top+body, true
	case actTop:
		top, follow = 0, false
	case actBottom:
		top, follow = maxTop, true
	}
	m.scrollTop = clampInt(top, 0, maxTop)
	m.followTail = follow && m.scrollTop >= maxTop
}

// toggleToolCard expands or collapses the last tool card in the active
// transcript, revealing inline diff hunks (0825).
func (m *Model) toggleToolCard(sid string) {
	sm := m.state.Sessions[sid]
	if sm == nil {
		return
	}
	for i := len(sm.Entries) - 1; i >= 0; i-- {
		if sm.Entries[i].Kind == reducer.EntryToolCall {
			c := *sm
			c.Entries = append([]reducer.Entry(nil), sm.Entries...)
			c.Entries[i].Expanded = !c.Entries[i].Expanded
			m.state.Sessions[sid] = &c
			return
		}
	}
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
