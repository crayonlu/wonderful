package app

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/keymap"
	"github.com/crayonlu/wonderful/tui/reducer"
)

// handleKey routes key presses through the focus-layer keymap (0828 §3.3).
func (m *Model) handleKey(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if isCtrlKey(k, "c") {
		return m, m.handleSafeCtrlC()
	}
	if m.helpOpen {
		return m, m.handleHelpKey(k)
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
	if m.historyOpen {
		return m.handleHistoryKey(k)
	}
	if m.searchActive {
		return m, m.handleSearchKey(k)
	}
	if m.sessionPaneOpen() {
		return m.handleSessionPaneKey(k)
	}
	// 0879: Ctrl+; / Ctrl+' toggles the follow-up queue pane in the session view.
	if m.state.View == reducer.ViewSession && isQueueToggleKey(k) {
		m.toggleQueuePane(m.activeSessionID())
		return m, nil
	}
	// 0880: session Ctrl+T opens the todos/plan pane; dashboard pin stays in
	// handleDashboardKey.
	if isCtrlKey(k, "t") && m.state.View == reducer.ViewSession {
		m.toggleTodosPane()
		return m, nil
	}
	// 0850: Ctrl+\ returns from the session view to the Dashboard (dashboard's
	// own Ctrl+\ behaviour stays owned by dashboard.HandleKey).
	if isCtrlKey(k, "\\") && m.state.View == reducer.ViewSession {
		m.promptFocused = false
		m.closePalette()
		m.setView(reducer.ViewDashboard)
		m.highlightDashboardSession()
		return m, nil
	}
	// 0851: Grok-compatible global chords (no new dependencies or UI packages).
	// Ctrl+P opens the slash palette, Ctrl+R the resume picker, and Ctrl+M the
	// model picker when scrollback (not the prompt) is focused.
	if isCtrlKey(k, "p") {
		return m, m.openCommandPalette()
	}
	if isCtrlKey(k, "r") {
		return m, m.openResumePicker()
	}
	if isCtrlKey(k, "m") && m.state.View == reducer.ViewSession && !m.promptFocused {
		return m, m.openModelPicker(m.activeSessionID())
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
	// 0867: Ctrl+E expands/collapses thinking cards only while scrollback is
	// focused. Prompt-focused Ctrl+E still jumps to end of line.
	if isCtrlKey(k, "e") && m.state.View == reducer.ViewSession && !m.promptFocused {
		return m, m.toggleThinkingCards()
	}
	if m.handleStashKey(k) {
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
	n := len(m.palette)
	if m.paletteKind == paletteAt {
		n = len(m.atCands)
	}
	if m.paletteKind == paletteArg && m.argBox != nil {
		n = len(m.argBox.filtered())
	}
	act := resolveKey(keyStroke(k), keymap.CtxAutocomplete, m.vimMode)
	if act == actNone && isSubmitKey(k) {
		act = actComplete
	}
	// 0859: the Dashboard Ctrl+P palette has no session draft to type into, so
	// filter its command list directly (e.g. "quit" selects /quit).
	if m.state.View == reducer.ViewDashboard && m.paletteKind == paletteSlash {
		switch act {
		case actInsertRune:
			m.paletteQuery += printable(k)
			m.palette = visibleCommands(m.paletteQuery, m.effectiveCommands(), m.availableOps)
			m.paletteSelected = 0
			return m, nil
		case actBackspace:
			r := []rune(m.paletteQuery)
			if len(r) > 0 {
				m.paletteQuery = string(r[:len(r)-1])
			}
			m.palette = visibleCommands(m.paletteQuery, m.effectiveCommands(), m.availableOps)
			m.paletteSelected = 0
			return m, nil
		case actClearLine:
			m.paletteQuery = ""
			m.palette = visibleCommands("", m.effectiveCommands(), m.availableOps)
			m.paletteSelected = 0
			return m, nil
		}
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
		// 0853: execute on every Enter-style encoding, not just literal "enter",
		// so /quit and /exit quit in real PTYs as well as unit tests.
		return m, m.applyPalette(sid, isSubmitKey(k) || act == actComplete)
	case actCancel:
		// 0853: Esc drops the trigger draft that opened the palette; argument
		// drafts (e.g. "/model ") stay intact.
		if m.paletteKind == paletteSlash && slashPaletteTriggerDraft(m.draftOf(sid)) {
			m.setDraft(sid, "")
		} else if m.paletteKind == paletteAt && atPaletteTriggerDraft(m.draftOf(sid)) {
			m.setDraft(sid, "")
		}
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
	// 0882: Shift+Tab cycles plan mode without writing the chord into the draft.
	if m.state.View == reducer.ViewSession && m.promptFocused && isShiftTab(k) {
		return m, m.togglePlanMode(sid)
	}
	// 0877: empty focused prompt `!` enters shell mode without inserting `!`.
	if m.handleShellBang(sid, k) {
		return m, nil
	}
	// 0853: on an empty, focused session prompt with no panel open, bare "?"
	// opens the keybindings cheat sheet advertised by the shortcuts bar.
	if m.state.View == reducer.ViewSession && m.promptFocused &&
		m.paletteKind == paletteNone && m.draftOf(sid) == "" && isHelpKey(k) {
		m.openHelp()
		return m, nil
	}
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
	if act == actNone && isSubmitKey(k) {
		act = actSubmit
	}
	switch act {
	case actSubmit:
		return m, m.submitPrompt(sid)
	case actMoveUp:
		if m.draftOf(sid) == "" && m.openHistoryPanel(sid) {
			return m, nil
		}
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
		// 0877: Esc leaves shell mode before the usual unfocus ladder.
		if m.shellMode {
			m.exitShellMode()
			return m, nil
		}
		// Esc unfocuses the prompt to CtxScrollback without clearing the draft.
		// 0852: during a working turn Esc never interrupts; point at the cancel chords.
		m.promptFocused = false
		m.closePalette()
		if m.isWorking(sid) {
			m.setNotice("Ctrl+C or Ctrl+X to interrupt")
		}
	case actFocusScrollback:
		// 0850: Tab hands focus to scrollback without touching the draft.
		m.promptFocused = false
		m.closePalette()
	case actPageUp, actPageDown:
		// 0850: PageUp/PageDown scroll the transcript even while the prompt is
		// focused, leaving the draft and focus untouched.
		m.scrollSession(sid, act)
	default:
		if m.editPromptKey(sid, k, act) {
			return m, m.refreshPalette(sid)
		}
	}
	return m, nil
}

func (m *Model) insertRune(sid, text string) { m.insertRuneAt(sid, text) }

func (m *Model) backspaceDraft(sid string) { m.backspaceAt(sid) }
