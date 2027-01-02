package app

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/dashboard"
	"github.com/crayonlu/wonderful/tui/keybinds"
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
	m.hoverCard = nil
	m.hoverKey = ""
	if m.settings != nil {
		return m.handleSettingsKey(k)
	}
	if m.imgViewer != nil {
		return m.handleImageViewerKey(k)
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
	if act, ok := m.matchKeybinding(keybinds.TableAlways, k); ok {
		return m, m.runKeybindAction(act)
	}
	if m.state.View == reducer.ViewSession && m.paletteKind == paletteNone {
		if act, ok := m.matchKeybinding(keybinds.TableAgentScreen, k); ok {
			return m, m.runKeybindAction(act)
		}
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
	if isCtrlKey(k, "\\") && m.state.View == reducer.ViewSession &&
		!m.keybinds.ReplacesDefault(keybinds.TableAlways, "open_dashboard") {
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
	// Grok: Ctrl+R opens Resume picker on Agent screen; on Dashboard Ctrl+R renames.
	if isCtrlKey(k, "r") && m.state.View != reducer.ViewDashboard {
		return m, m.openResumePicker()
	}
	// Grok: Ctrl+M toggles multiline when prompt is focused, opens model picker otherwise.
	if (k.String() == "ctrl+m" || k.Keystroke() == "ctrl+m") &&
		m.state.View == reducer.ViewSession && m.promptFocused && m.paletteKind == paletteNone {
		m.multilineDefault = !m.multilineDefault
		m.setNotice("Multiline mode: " + map[bool]string{true: "on (Enter newline, Shift/Alt+Enter send)", false: "off (Enter send)"}[m.multilineDefault])
		return m, nil
	}
	if (k.String() == "ctrl+m" || k.Keystroke() == "ctrl+m") &&
		m.state.View == reducer.ViewSession && m.paletteKind == paletteNone &&
		!m.keybinds.ReplacesDefault(keybinds.TableAgentScreen, "model_picker") {
		return m, m.openModelPicker(m.activeSessionID())
	}
	// Grok: Ctrl+O copies the latest reply (same as /copy); Ctrl+Shift+O toggles all cards.
	if (isCtrlKey(k, "o") || isCtrlKey(k, "shift+o")) && m.state.View == reducer.ViewSession && m.paletteKind == paletteNone {
		if k.Mod&tea.ModShift != 0 || strings.Contains(k.Keystroke(), "shift") {
			return m, m.toggleAllCards()
		}
		return m, m.copyLastAssistant(m.activeSessionID())
	}
	if isCtrlKey(k, "f") && m.state.View == reducer.ViewSession {
		m.openSearch()
		return m, nil
	}
	// 0867: Ctrl+E expands/collapses thinking cards only while scrollback is
	// focused. Prompt-focused Ctrl+E still jumps to end of line.
	if isCtrlKey(k, "e") && m.state.View == reducer.ViewSession && !m.promptFocused &&
		!m.keybinds.ReplacesDefault(keybinds.TableAgentScreen, "expand_all_thinking") {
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
	// ui.double_escape = "rewind": on an idle session with an empty draft and
	// existing turns, two Esc presses within 1.5s open rewind checkpoints.
	if m.doubleEscape == "rewind" && m.state.View == reducer.ViewSession &&
		m.paletteKind == paletteNone && k.Code == tea.KeyEscape && k.Mod == 0 {
		sid := m.activeSessionID()
		sm := m.state.Sessions[sid]
		if sm != nil && len(sm.Entries) > 0 && !m.isWorking(sid) && strings.TrimSpace(m.draftOf(sid)) == "" {
			now := m.now().UnixMilli()
			if m.lastEmptyEscSID == sid && now-m.lastEmptyEscAt <= 1500 {
				m.lastEmptyEscAt = 0
				m.promptFocused = false
				m.closePalette()
				return m, m.openRewind(sid)
			}
			m.lastEmptyEscAt = now
			m.lastEmptyEscSID = sid
		}
	} else if k.String() != "esc" {
		m.lastEmptyEscAt = 0
	}
	// Grok global chords: Ctrl+N (double-press -> new session), Ctrl+Q (double-press -> quit).
	if m.paletteKind == paletteNone {
		if handled, mm, cmd := m.handleGrokGlobalKeys(k); handled {
			return mm, cmd
		}
	}
	// Ctrl+V (Grok macOS/Linux) and Alt+V paste clipboard image or text into prompt.
	isPasteMediaChord := (k.Mod&tea.ModAlt != 0 && (k.String() == "alt+v" || k.Keystroke() == "alt+v")) || isCtrlKey(k, "v")
	if isPasteMediaChord &&
		(m.state.View == reducer.ViewSession || m.state.View == reducer.ViewDashboard) && !m.modalOverlayCapturingKeys() {
		if m.state.View == reducer.ViewSession {
			m.promptFocused = true
		} else {
			m.dashFocus = dashboard.ZoneDispatch
		}
		return m, m.pasteClipboardMediaCmd(m.attachmentMapKey())
	}
	// Grok-style F2 / Ctrl+, opens Settings on the agent screen (rebindable via open_settings).
	if m.state.View == reducer.ViewSession && m.paletteKind == paletteNone &&
		!m.keybinds.ReplacesDefault(keybinds.TableAgentScreen, "open_settings") &&
		(k.Code == tea.KeyF2 || isCtrlKey(k, ",")) {
		m.openSettings("")
		return m, nil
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
	if m.dashComposerPaletteActive() {
		return m.handleDashComposerPaletteKey(k)
	}
	sid := m.activeSessionID()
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
		m.movePaletteSelection(-1)
	case actMoveDown:
		m.movePaletteSelection(1)
	case actComplete, actTab, actConfirm:
		// 0853: execute on every Enter-style encoding, not just literal "enter",
		// so /quit and /exit quit in real PTYs as well as unit tests.
		return m, m.applyPalette(sid, isSubmitKey(k) || act == actComplete)
	case actCancel:
		// Ctrl+P opened palette snapshots the pre-palette draft and restores it
		// on Esc; typed trigger palettes drop only their trigger token (0853).
		if m.palettePrevDraftSet {
			m.restorePalettePrevDraft(sid)
			return m, nil
		}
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
	// Grok: Left arrow on an empty focused session prompt opens the Agent Dashboard.
	if m.state.View == reducer.ViewSession && m.promptFocused && m.paletteKind == paletteNone &&
		m.draftOf(sid) == "" && k.Mod == 0 && (k.String() == "left" || k.Keystroke() == "left") {
		m.promptFocused = false
		m.setView(reducer.ViewDashboard)
		m.dashFocus = dashboard.ZoneList
		m.highlightDashboardSession()
		return m, nil
	}
	if m.vimSetting == "all" && m.promptVimNormal {
		return m.handlePromptVimNormal(sid, k)
	}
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
	// 0836: Ctrl+J queues a follow-up while working, otherwise inserts a newline;
	// never fall through to Enter submit on LF/Ctrl+J encodings.
	if k.String() == "ctrl+j" || k.Keystroke() == "ctrl+j" {
		if m.isWorking(sid) && strings.TrimSpace(m.draftOf(sid)) != "" {
			text := strings.TrimSpace(m.draftOf(sid))
			m.consumeDraft(sid)
			m.closePalette()
			return m, m.queueFollowUp(sid, text)
		}
		m.insertNewlineAt(sid)
		return m, m.refreshPalette(sid)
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
	if m.multilineDefault {
		if isShiftEnter(k) || isAltEnterKey(k) {
			return m, m.submitPrompt(sid)
		}
		if isSubmitKey(k) {
			m.insertNewlineAt(sid)
			return m, m.refreshPalette(sid)
		}
	}
	if k.String() == "backspace" && m.draftOf(sid) == "" && m.removeLastAttachment(sid) {
		return m, nil
	}
	act := resolveKey(keyStroke(k), keymap.CtxPrompt, m.vimMode)
	if act == actNone && isSubmitKey(k) {
		act = actSubmit
	}
	switch act {
	case actSubmit:
		return m, m.submitPrompt(sid)
	case actMoveUp:
		if m.moveCursorVertical(sid, -1) {
			return m, nil
		}
		if m.draftOf(sid) == "" && m.openHistoryPanel(sid) {
			return m, nil
		}
		if text, ok := m.drafts.HistoryPrev(sid); ok {
			m.setDraftFromHistory(sid, text)
			return m, m.refreshPalette(sid)
		}
	case actMoveDown:
		if m.moveCursorVertical(sid, 1) {
			return m, nil
		}
		if text, ok := m.drafts.HistoryNext(sid); ok {
			m.setDraftFromHistory(sid, text)
			return m, m.refreshPalette(sid)
		}
	case actCursorEnd:
		if !m.followTail && k.String() == "end" {
			m.scrollSession(sid, actBottom)
			return m, nil
		}
		if m.editPromptKey(sid, k, act) {
			return m, m.refreshPalette(sid)
		}
	case actCancel:
		// 0877: Esc leaves shell mode before the usual unfocus ladder.
		if m.shellMode {
			m.exitShellMode()
			return m, nil
		}
		// [keys] vim = "all": Esc in Insert mode enters prompt Normal mode.
		if m.vimSetting == "all" {
			m.promptVimNormal = true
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
		m.promptVimNormal = false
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

func isAltEnterKey(k tea.KeyPressMsg) bool {
	return k.Code == tea.KeyEnter && k.Mod&tea.ModAlt != 0
}
