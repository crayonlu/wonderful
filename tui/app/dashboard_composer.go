package app

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/commands"
	"github.com/crayonlu/wonderful/tui/dashboard"
	"github.com/crayonlu/wonderful/tui/reducer"
	"github.com/crayonlu/wonderful/tui/shortcuts"
)

// dashComposerPaletteActive reports whether an open completion palette belongs
// to the Dashboard dispatch composer (as opposed to Dashboard Ctrl+P's blind
// paletteQuery mode or roster search).
func (m *Model) dashComposerPaletteActive() bool {
	return m.state.View == reducer.ViewDashboard && !m.dashSearch &&
		(m.dashDraft != "" || (m.dashFocus == dashboard.ZoneDispatch && m.paletteKind != paletteSlash))
}

// dashboardCompletionCwd resolves the workspace directory for @ completion on
// the Dashboard composer from the selected roster row, falling back to cfg.Cwd.
func (m *Model) dashboardCompletionCwd() string {
	if sid := m.selectedDashboardSession(); sid != "" {
		if row, ok := m.state.Roster[sid]; ok && row.Cwd != "" {
			return row.Cwd
		}
	}
	return m.cfg.Cwd
}

// refreshDashPalette recomputes slash, argument or @ file completion for the
// Dashboard composer draft (mirrors refreshPalette on the session prompt).
func (m *Model) refreshDashPalette() tea.Cmd {
	if !m.dashComposerPaletteActive() {
		m.closePalette()
		return nil
	}
	draft := m.dashDraft
	if strings.HasPrefix(draft, "/") {
		if idx := strings.IndexAny(draft, " \t"); idx >= 0 {
			if kind, ok := closedSetArgKind(strings.TrimPrefix(draft[:idx], "/")); ok {
				sid := m.selectedDashboardSession()
				if sid == "" {
					m.closePalette()
					return nil
				}
				filter := strings.TrimLeft(draft[idx+1:], " \t")
				reuse := m.paletteKind == paletteArg && m.argBox != nil &&
					m.argBox.Kind == kind && m.argBox.SessionID == sid
				m.paletteKind = paletteArg
				if reuse {
					m.argBox.Filter = filter
				} else {
					m.argBox = m.newArgBox(kind, sid, filter)
				}
				m.paletteSelected = 0
				m.atCands = nil
				m.palette = nil
				if !reuse && m.argBox.Loading {
					return m.opCall(sid, "model.list", nil)
				}
				return nil
			}
		}
		if !strings.ContainsAny(draft, " \t\r\n") {
			q := strings.TrimPrefix(draft, "/")
			if m.paletteKind != paletteSlash || m.paletteQuery != q {
				m.paletteSelected = 0
			}
			m.paletteQuery = q
			m.palette = visibleCommands(q, m.effectiveCommands(), m.availableOps)
			m.paletteKind = paletteSlash
			m.paletteSelected = clampInt(m.paletteSelected, 0, maxInt(len(m.palette)-1, 0))
			m.atCands = nil
			return nil
		}
	}
	if token, _, ok := commands.CompletionToken(draft, byteOffsetAtRune(draft, m.dashCursorOf())); ok {
		q := strings.TrimPrefix(token, commands.ATTrigger)
		cands, err := commands.FileCandidates(m.dashboardCompletionCwd(), q, commands.MaxFileResults)
		if err == nil {
			m.atCands = cands
			m.paletteKind = paletteAt
			m.paletteSelected = clampInt(m.paletteSelected, 0, maxInt(len(m.atCands)-1, 0))
			m.palette = nil
			return nil
		}
	}
	m.closePalette()
	return nil
}

// handleDashComposerPaletteKey routes keys while a Dashboard composer palette
// is open: typing edits m.dashDraft visibly (never a hidden query), Up/Down moves
// the highlight, Tab completes, Enter executes, Esc closes the menu only.
func (m *Model) handleDashComposerPaletteKey(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch {
	case isSettingsEsc(k):
		m.closePalette()
		return m, nil
	case k.String() == "tab":
		return m, m.applyDashPalette(false)
	case isSubmitKey(k):
		return m, m.applyDashPalette(true)
	case k.String() == "up":
		m.movePaletteSelection(-1)
		return m, nil
	case k.String() == "down":
		m.movePaletteSelection(1)
		return m, nil
	case k.String() == "pgup":
		for range 4 {
			m.movePaletteSelection(-1)
		}
		return m, nil
	case k.String() == "pgdown":
		for range 4 {
			m.movePaletteSelection(1)
		}
		return m, nil
	case k.String() == "backspace" || k.String() == "left" || k.String() == "right" ||
		isCtrlKey(k, "w") || isCtrlKey(k, "u"):
		m.editDashboardDraftKey(k)
		return m, m.refreshDashPalette()
	default:
		if text := printable(k); text != "" {
			m.insertDashRune(text)
			return m, m.refreshDashPalette()
		}
	}
	return m, nil
}

func (m *Model) applyDashPalette(execute bool) tea.Cmd {
	switch m.paletteKind {
	case paletteSlash:
		// A typed argument draft like "/theme dark" runs verbatim on Enter rather
		// than being rewritten to the bare command name.
		if execute && strings.ContainsAny(strings.TrimSpace(m.dashDraft), " \t") {
			m.closePalette()
			_, cmd := m.submitDashboardComposerDraft()
			return cmd
		}
		if m.paletteSelected < 0 || m.paletteSelected >= len(m.palette) {
			m.closePalette()
			if execute {
				_, cmd := m.submitDashboardComposerDraft()
				return cmd
			}
			return nil
		}
		item := m.palette[m.paletteSelected]
		name := "/" + item.Spec.Name
		sid := m.selectedDashboardSession()
		// Closed-set pickers (/model, /effort) work for the highlighted row session.
		if sid != "" {
			if cmd, opened := m.pickerCommand(sid, name); opened {
				m.setDashDraft("")
				m.closePalette()
				return cmd
			}
		}
		if !item.Available && item.Spec.Action.UIKind == "" {
			m.setNotice("WF0829: unavailable op " + item.Spec.Action.OpID)
			m.closePalette()
			return nil
		}
		if execute && !strings.Contains(item.Spec.ArgHint, "<") {
			m.setDashDraft(name)
			m.closePalette()
			_, cmd := m.submitDashboardComposerDraft()
			return cmd
		}
		if item.Spec.ArgHint != "" {
			name += " "
		}
		m.setDashDraft(name)
		m.closePalette()
		return nil

	case paletteArg:
		if m.argBox == nil {
			m.closePalette()
			return nil
		}
		items := m.argBox.filtered()
		sid := m.selectedDashboardSession()
		if execute {
			if m.paletteSelected >= 0 && m.paletteSelected < len(items) && sid != "" {
				cmd := m.pickerSubmit(&pickerModal{Kind: m.argBox.Kind, SessionID: sid}, items[m.paletteSelected])
				m.setDashDraft("")
				m.closePalette()
				return cmd
			}
			m.closePalette()
			return nil
		}
		if m.paletteSelected >= 0 && m.paletteSelected < len(items) {
			updated := "/" + m.argBox.Kind + " " + items[m.paletteSelected].ID
			m.setDashDraft(updated)
			m.closePalette()
		}
		return nil

	case paletteAt:
		if m.paletteSelected < 0 || m.paletteSelected >= len(m.atCands) {
			m.closePalette()
			return nil
		}
		cand := m.atCands[m.paletteSelected]
		draft := m.dashDraft
		updated, newBytePos := commands.ApplyFileCompletion(draft, byteOffsetAtRune(draft, m.dashCursorOf()), cand.Path, cand.IsDir)
		m.dashDraft = updated
		m.setDashCursor(len([]rune(updated[:newBytePos])))
		m.closePalette()
		return nil
	}
	m.closePalette()
	return nil
}

// submitDashboardSlash resolves leading-slash input on the Dashboard composer
// into pager-global UI actions or operations on the selected row session rather
// than spawning a new session with the command text as a prompt.
// Returns (handled, cmd).
func (m *Model) submitDashboardSlash(text string) (bool, tea.Cmd) {
	if !strings.HasPrefix(text, "/") {
		return false, nil
	}
	// 0859: /quit and /exit stay local client quit on Dashboard.
	if dashboardQuitCommand(text) {
		m.setDashDraft("")
		m.closePalette()
		_ = m.Close()
		return true, tea.Quit
	}
	if _, ok := trimSlashHelp(text); ok {
		m.setDashDraft("")
		m.closePalette()
		m.openHelp()
		return true, nil
	}
	res := commands.ResolveSlashInput(text, m.effectiveCommands(), m.availableOps)
	if !res.Handled {
		if commands.UnknownSlash(text, m.effectiveCommands()) {
			m.setDashDraft("")
			m.closePalette()
			fields := strings.Fields(text)
			m.setNotice("Unknown command: " + fields[0])
			return true, nil
		}
		// Path-like input (e.g. "/tmp/foo broken") is ordinary task text.
		return false, nil
	}

	if !strings.EqualFold(res.Command, "delete") {
		m.disarmDeleteSlash()
	}
	sid := m.selectedDashboardSession()
	m.setDashDraft("")
	m.closePalette()

	if res.Unavailable && res.UIAction == "" {
		m.setNotice("WF0829: command unavailable on server (" + res.OpID + ")")
		return true, nil
	}
	if res.UIAction != "" {
		if res.UIAction == uiKindFollowUp {
			fields := strings.Fields(text)
			arg := ""
			if len(fields) > 1 {
				arg = strings.Join(fields[1:], " ")
			}
			if sid == "" || arg == "" {
				m.setNotice("Select a target session on Dashboard first")
				return true, nil
			}
			return true, m.queueFollowUp(sid, arg)
		}
		return true, m.executeUIActionArg(res.UIAction, sid, text)
	}
	if res.OpID != "" {
		if sid == "" {
			m.setNotice("Select a target session on Dashboard first")
			return true, nil
		}
		if cmd, opened := m.pickerCommand(sid, text); opened {
			return true, cmd
		}
		return true, m.opCall(sid, res.OpID, res.OpArgs)
	}
	return true, nil
}

// dashboardComposerFooterHints reports whether the Dashboard composer should
// show composer-specific footer hints instead of list shortcuts.
func (m *Model) dashboardComposerFooterHints() bool {
	return m.state.View == reducer.ViewDashboard && !m.dashSearch &&
		(m.dashFocus == dashboard.ZoneDispatch || m.dashDraft != "")
}

func (m *Model) dashboardComposerHints() []shortcuts.Hint {
	label := "send"
	trimmed := strings.TrimSpace(m.dashDraft)
	if dashboardQuitCommand(m.dashDraft) {
		label = "quit"
	} else if strings.HasPrefix(trimmed, "/") {
		label = "run"
	}
	complete := shortcuts.Hint{Keys: "Tab", Label: "complete"}
	if trimmed == "" {
		complete = shortcuts.Hint{Keys: "/ · @", Label: "complete"}
	}
	return []shortcuts.Hint{
		{Keys: "Enter", Label: label, Pinned: true},
		complete,
		{Keys: "Esc", Label: "list", Pinned: true},
	}
}
