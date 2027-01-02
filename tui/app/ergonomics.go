package app

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/dashboard"
	"github.com/crayonlu/wonderful/tui/reducer"
	"github.com/crayonlu/wonderful/tui/subagents"
	"github.com/crayonlu/wonderful/tui/transcript"
)

const (
	// quitConfirmWindowMS is the 1.5s double-Ctrl+C confirmation window (0828/0838).
	quitConfirmWindowMS = 1500
	// wheelScrollLines is how many transcript lines one wheel notch scrolls.
	wheelScrollLines = 3
)

// handleMouseWheel implements AC-0838-1: wheel up/down scrolls the session
// transcript (maintaining followTail), or moves the dashboard selection.
// Open overlays and palettes own the wheel so the transcript never moves
// underneath them.
func (m *Model) handleMouseWheel(v tea.MouseWheelMsg) {
	var dir int
	switch v.Button {
	case tea.MouseWheelUp:
		dir = -1
	case tea.MouseWheelDown:
		dir = 1
	default:
		return
	}
	if m.invertScroll {
		dir = -dir
	}
	if m.handleOverlayWheel(dir) {
		return
	}
	if m.state.View == reducer.ViewSession {
		m.scrollSessionLines(m.activeSessionID(), dir*m.wheelLinesPerTick())
		return
	}
	key := dashboard.KeyDown
	if dir < 0 {
		key = dashboard.KeyUp
	}
	ux := m.dashboardUX()
	next, _ := dashboard.HandleKey(ux, dashboard.KeyEvent{Kind: key}, m.now().UnixMilli())
	m.saveDashboardUX(next)
}

// handleMouseClick focuses the composer when clicked, switches to scrollback
// when clicking the transcript, and selects/opens dashboard session rows.
func (m *Model) handleMouseClick(v tea.MouseClickMsg) tea.Cmd {
	if v.Button != tea.MouseLeft {
		return nil
	}
	if cmd, handled := m.handleOverlayClick(v); handled {
		return cmd
	}
	if m.hoverCard != nil && m.hoverCard.box.W > 0 {
		b := m.hoverCard.box
		if v.X >= b.X && v.X < b.X+b.W && v.Y >= b.Y && v.Y < b.Y+b.H {
			return m.openImageViewer(m.hoverCard.target)
		}
	}
	height := clampInt(m.size.Height, minHeight, maxHeight)
	composerTop := m.composerTop
	if composerTop <= 0 {
		composerTop = maxInt(height-4, 2)
	}
	if m.state.View == reducer.ViewSession {
		if v.Y >= composerTop && v.Y < height-1 {
			m.placeComposerCaret(v)
			m.promptFocused = true
			sid := m.activeSessionID()
			draft := m.draftOf(sid)
			if strings.HasPrefix(draft, "/") || strings.HasPrefix(draft, "@") {
				return m.refreshPalette(sid)
			}
			return nil
		}
		if v.Y >= 2 && v.Y < composerTop {
			if c, ok := m.chipSpanAt(v.X, v.Y); ok {
				if v.X >= c.removeX0 && v.X < c.removeX {
					list := m.promptAttachments[c.key]
					if c.index >= 0 && c.index < len(list) {
						m.promptAttachments[c.key] = append(list[:c.index], list[c.index+1:]...)
						m.setNotice("Removed image attachment")
					}
					return nil
				}
				return m.openImageViewer(imageRefTarget{key: "file:" + c.path, source: "local", value: c.path, label: filepathBaseName(c.path)})
			}
			if t, ok := m.imageTokenSpanAt(v.X, v.Y); ok {
				return m.openImageViewer(t)
			}
			if m.toggleClickedTranscriptEntry(v.Y) {
				return nil
			}
			m.closePalette()
			m.promptFocused = false
		}
		return nil
	}
	// Dashboard view.
	if v.Y >= composerTop && v.Y < height-1 {
		m.dashSearch = false
		m.dashFocus = dashboard.ZoneDispatch
		m.placeDashboardCaret(v)
		return nil
	}
	if rowIdx, ok := m.dashRowY[v.Y]; ok && rowIdx >= 0 {
		rows := m.dashboardRows()
		if rowIdx < len(rows) && rows[rowIdx].Kind == dashboard.RowSectionHeader {
			m.toggleDashboardGroup(rows[rowIdx].Group)
			return nil
		}
		if rowIdx < len(rows) && rows[rowIdx].Kind == dashboard.RowMore {
			m.expandDashboardMore(rows[rowIdx].Group)
			return nil
		}
		if rowIdx < len(rows) && rows[rowIdx].Kind == dashboard.RowEntry {
			m.dashFocus = dashboard.ZoneList
			// Right-edge age / [✗] cell: click twice to archive (Grok).
			pad := m.layoutPad(m.size.Width)
			if v.X >= m.size.Width-pad-8 {
				sid := rows[rowIdx].SessionID
				m.selected = rowIdx
				now := m.now().UnixMilli()
				if m.deleteArmedID == sid && m.deleteArmedUntil > now {
					return m.archiveSessionCmd(sid)
				}
				if m.sessionDeleteBusy(sid) {
					m.setNotice("Cannot archive a working session — Ctrl+X stops its turn first")
					return nil
				}
				m.disarmDeleteAll()
				m.deleteArmedID = sid
				m.deleteArmedUntil = now + 2000
				return nil
			}
			if m.selected == rowIdx {
				sid := rows[rowIdx].SessionID
				m.tr.TrackSession(sid)
				m.selectSession(sid)
				m.syncSessionState(sid)
				m.promptFocused = true
				return m.syncSession(sid)
			}
			m.selected = rowIdx
			return nil
		}
	}
	m.dashFocus = dashboard.ZoneList
	return nil
}

func (m *Model) scrollSessionLines(sid string, delta int) {
	m.pinnedSendTop = false
	sm := m.state.Sessions[sid]
	if sm == nil {
		return
	}
	body := m.sessionViewportHeight()
	total := transcript.EstimateTotalHeight(sm, m.transcriptWrapWidth(clampInt(m.size.Width, minWidth, maxWidth)), m.cache)
	maxTop := maxInt(total-body, 0)
	top := m.scrollTop
	if m.followTail {
		top = maxTop
	}
	top = clampInt(top+delta, 0, maxTop)
	m.scrollTop = top
	m.followTail = top >= maxTop
}

// handlePaste implements AC-0838-2: bracketed paste inserts atomically at the
// cursor and never submits, even when the text contains newlines.
func (m *Model) handlePaste(v tea.PasteMsg) tea.Cmd {
	if v.Content == "" || m.state.View != reducer.ViewSession ||
		m.helpOpen || m.settings != nil || m.perm != nil || m.ask != nil || m.plan != nil || m.rewind != nil ||
		m.sessionPaneOpen() {
		return nil
	}
	sid := m.activeSessionID()
	if sid == "" || m.isChildSession(sid) {
		return nil
	}
	// Pasting local image file path(s) attaches them as image chips.
	if paths := pastedImagePaths(v.Content, m.sessionCwdForMedia(sid)); len(paths) > 0 {
		for _, p := range paths {
			m.addAttachment(sid, p)
		}
		return nil
	}
	m.promptFocused = true
	m.insertRuneAt(sid, strings.ReplaceAll(v.Content, "\r\n", "\n"))
	return m.refreshPalette(sid)
}

// handleSafeCtrlC implements AC-0838-3's escalation ladder, revised by 0852:
// dismiss overlay -> cancel modal -> (working: clear draft or cancel turn) ->
// arm/execute 1.5s quit.
func (m *Model) handleSafeCtrlC() tea.Cmd {
	if m.helpOpen {
		m.closeHelp()
		return nil
	}
	if m.settings != nil {
		m.closeSettings()
		return nil
	}
	if m.imgViewer != nil {
		m.imgViewer = nil
		return nil
	}
	if m.sessionPaneOpen() {
		m.queueOpen = false
		m.todosOpen = false
		m.blockViewerOpen = false
		return nil
	}
	if m.historyOpen {
		m.closeHistoryPanel(m.activeSessionID(), true)
		return nil
	}
	if m.paletteKind != paletteNone {
		m.closePalette()
		return nil
	}
	if m.picker != nil {
		m.picker = nil
		return nil
	}
	if m.searchActive {
		m.closeSearch()
		return nil
	}
	if m.state.View == reducer.ViewDashboard && m.dashDraft != "" {
		m.setDashDraft("")
		m.closePalette()
		m.setNotice("Draft cleared")
		return nil
	}
	esc := tea.KeyPressMsg{Code: tea.KeyEscape}
	switch {
	case m.perm != nil:
		return m.handlePermissionKey(esc)
	case m.ask != nil:
		return m.handleAskKey(esc)
	case m.plan != nil:
		return m.handlePlanKey(esc)
	case m.rewind != nil:
		return m.handleRewindKey(esc)
	}
	now := m.now().UnixMilli()
	sid := m.activeSessionID()
	// 0852: child sessions are read-only; Ctrl+C never sends a prompt and only
	// cancels when the child declared the cancel capability.
	if sid != "" && m.isChildSession(sid) {
		sm := m.state.Sessions[sid]
		var parent *reducer.SessionModel
		if sm != nil {
			parent = m.state.Sessions[sm.ParentSessionID]
		}
		if action, ok := subagents.Cancel(parent, sid); ok {
			return m.callCmd("session/cancel", map[string]any{"sessionId": action.SessionID})
		}
		return nil
	}
	if sid != "" && m.isWorking(sid) {
		// 0852: a running parent turn absorbs Ctrl+C before the quit ladder.
		m.quitArmedUntil = 0
		if m.draftOf(sid) != "" {
			m.setDraft(sid, "")
			m.setNotice("Draft cleared")
			return nil
		}
		return m.interruptWorkingTurn(sid)
	}
	if sid != "" && m.draftOf(sid) != "" {
		m.setDraft(sid, "")
		m.quitArmedUntil = now + quitConfirmWindowMS
		m.setNotice("Draft cleared · Press Ctrl+C again to quit")
		return nil
	}
	if m.singleCtrlCQuit || now < m.quitArmedUntil {
		_ = m.Close()
		return tea.Quit
	}
	m.quitArmedUntil = now + quitConfirmWindowMS
	m.setNotice("Press Ctrl+C again to quit")
	return nil
}
