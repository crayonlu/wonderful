package app

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/planreview"
	"github.com/crayonlu/wonderful/tui/prompt"
	"github.com/crayonlu/wonderful/tui/reducer"
)

func (m *Model) overlayCapturesMouse() bool {
	return m.helpOpen || m.perm != nil || m.ask != nil || m.plan != nil ||
		m.rewind != nil || m.picker != nil || m.historyOpen ||
		m.queueOpen || m.todosOpen || m.blockViewerOpen ||
		m.paletteKind != paletteNone
}

func (m *Model) handleOverlayWheel(dir int) bool {
	switch {
	case m.paletteKind != paletteNone:
		m.movePaletteSelection(dir)
		return true
	case m.picker != nil:
		m.movePickerSelection(dir)
		return true
	case m.perm != nil:
		if dir < 0 {
			_ = m.handlePermissionKey(tea.KeyPressMsg{Code: tea.KeyUp})
		} else {
			_ = m.handlePermissionKey(tea.KeyPressMsg{Code: tea.KeyDown})
		}
		return true
	case m.ask != nil:
		if dir < 0 {
			_ = m.handleAskKey(tea.KeyPressMsg{Code: tea.KeyUp})
		} else {
			_ = m.handleAskKey(tea.KeyPressMsg{Code: tea.KeyDown})
		}
		return true
	case m.plan != nil:
		if dir < 0 {
			_ = m.handlePlanKey(tea.KeyPressMsg{Code: tea.KeyUp})
		} else {
			_ = m.handlePlanKey(tea.KeyPressMsg{Code: tea.KeyDown})
		}
		return true
	case m.rewind != nil:
		m.rewind.Move(dir)
		return true
	case m.historyOpen:
		sid := m.activeSessionID()
		h := m.drafts.History(sid)
		if dir < 0 && m.historyIndex > 0 {
			m.historyIndex--
			m.setDraftFromHistory(sid, h[m.historyIndex])
		} else if dir > 0 && m.historyIndex+1 < len(h) {
			m.historyIndex++
			m.setDraftFromHistory(sid, h[m.historyIndex])
		}
		return true
	case m.blockViewerOpen:
		if dir < 0 {
			m.blockViewerScroll = maxInt(m.blockViewerScroll-1, 0)
		} else {
			m.blockViewerScroll++
		}
		return true
	case m.helpOpen || m.queueOpen || m.todosOpen:
		return true
	}
	return false
}

func (m *Model) movePaletteSelection(dir int) {
	n := len(m.palette)
	if m.paletteKind == paletteAt {
		n = len(m.atCands)
	}
	if m.paletteKind == paletteArg && m.argBox != nil {
		n = len(m.argBox.filtered())
	}
	if n <= 0 {
		return
	}
	m.paletteSelected = (m.paletteSelected + dir + n) % n
}

func (m *Model) movePickerSelection(dir int) {
	if m.picker == nil {
		return
	}
	n := len(m.picker.filtered())
	if n <= 0 {
		return
	}
	m.picker.Selected = (m.picker.Selected + dir + n) % n
}

func (m *Model) handleOverlayClick(v tea.MouseClickMsg) (tea.Cmd, bool) {
	if m.paletteKind != paletteNone {
		return m.handlePaletteClick(v), true
	}
	if !m.overlayCapturesMouse() {
		return nil, false
	}
	if m.blockViewerOpen {
		return nil, true
	}
	if idx, ok := m.modalRowY[v.Y]; ok {
		return m.clickModalRow(idx), true
	}
	if m.modalBounds.contains(v.X, v.Y) {
		return nil, true
	}
	return m.dismissOverlayFromBackdrop(), true
}

func (m *Model) handlePaletteClick(v tea.MouseClickMsg) tea.Cmd {
	if idx, ok := m.paletteRowY[v.Y]; ok {
		m.paletteSelected = idx
		sid := m.activeSessionID()
		if m.state.View == reducer.ViewDashboard {
			sid = ""
		}
		return m.applyPalette(sid, true)
	}
	if m.paletteBounds.contains(v.X, v.Y) {
		return nil
	}
	height := clampInt(m.size.Height, minHeight, maxHeight)
	composerTop := m.composerTop
	if composerTop <= 0 {
		composerTop = maxInt(height-4, 2)
	}
	sid := m.activeSessionID()
	draft := m.draftOf(sid)
	if m.state.View == reducer.ViewSession && v.Y >= composerTop && v.Y < height-1 {
		m.promptFocused = true
		m.placeComposerCaret(v)
		if strings.HasPrefix(draft, "/") || strings.HasPrefix(draft, "@") {
			return m.refreshPalette(sid)
		}
	}
	m.dismissPaletteLikeEsc()
	return nil
}

func (m *Model) dismissPaletteLikeEsc() {
	sid := m.activeSessionID()
	if m.paletteKind == paletteSlash && slashPaletteTriggerDraft(m.draftOf(sid)) {
		m.setDraft(sid, "")
	} else if m.paletteKind == paletteAt && atPaletteTriggerDraft(m.draftOf(sid)) {
		m.setDraft(sid, "")
	}
	m.closePalette()
}

func (m *Model) clickModalRow(idx int) tea.Cmd {
	switch {
	case m.picker != nil:
		items := m.picker.filtered()
		if idx < 0 || idx >= len(items) {
			return nil
		}
		m.picker.Selected = idx
		return m.pickerSubmit(m.picker, items[idx])
	case m.perm != nil:
		if idx < 0 || idx >= len(m.perm.Options) {
			return nil
		}
		m.perm.Selected = idx
		return m.handlePermissionKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	case m.ask != nil:
		return m.clickAskRow(idx)
	case m.plan != nil:
		if idx < 0 || idx > 2 {
			return nil
		}
		if m.plan.Selected == idx && m.plan.Focus == planreview.FocusPlanPrompt {
			return m.handlePlanKey(tea.KeyPressMsg{Code: tea.KeyEnter})
		}
		m.plan.Selected = idx
		m.plan.Focus = planreview.FocusPlanPrompt
		return nil
	case m.rewind != nil:
		if idx < 0 || idx >= len(m.rewind.Points) {
			return nil
		}
		if m.rewind.Selected == idx {
			return m.handleRewindKey(tea.KeyPressMsg{Code: tea.KeyEnter})
		}
		m.rewind.Selected = idx
		return nil
	case m.historyOpen:
		sid := m.activeSessionID()
		h := m.drafts.History(sid)
		if idx < 0 || idx >= len(h) {
			return nil
		}
		m.historyIndex = idx
		m.setDraftFromHistory(sid, h[idx])
		m.closeHistoryPanel(sid, false)
		return nil
	}
	return nil
}

func (m *Model) clickAskRow(idx int) tea.Cmd {
	if m.ask == nil || len(m.ask.Questions) == 0 {
		return nil
	}
	q := m.ask.Questions[m.ask.Page]
	if idx < 0 || idx >= len(q.Options) {
		return nil
	}
	if m.ask.Highlight == idx {
		return m.handleAskKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	}
	m.ask.Highlight = idx
	if q.MultiSelect {
		if m.ask.Checked[m.ask.Page] != nil {
			m.ask.Checked[m.ask.Page][idx] = !m.ask.Checked[m.ask.Page][idx]
		}
	} else {
		next, _ := prompt.HandleAskKey(*m.ask, prompt.Key{Kind: prompt.KeySpace})
		m.ask = &next
	}
	return nil
}

func (m *Model) dismissOverlayFromBackdrop() tea.Cmd {
	switch {
	case m.helpOpen:
		m.closeHelp()
	case m.picker != nil:
		m.picker = nil
	case m.historyOpen:
		m.closeHistoryPanel(m.activeSessionID(), true)
	case m.queueOpen:
		m.queueOpen = false
	case m.todosOpen:
		m.todosOpen = false
	case m.perm != nil:
		return m.handlePermissionKey(tea.KeyPressMsg{Code: tea.KeyEscape})
	case m.ask != nil:
		return m.handleAskKey(tea.KeyPressMsg{Code: tea.KeyEscape})
	case m.plan != nil:
		return m.handlePlanKey(tea.KeyPressMsg{Code: tea.KeyEscape})
	case m.rewind != nil:
		return m.handleRewindKey(tea.KeyPressMsg{Code: tea.KeyEscape})
	}
	return nil
}

func (m *Model) toggleClickedTranscriptEntry(y int) bool {
	id, ok := m.transcriptRowEntry[y]
	if !ok || id == "" {
		return false
	}
	sid := m.activeSessionID()
	sm := m.state.Sessions[sid]
	if sm == nil {
		return false
	}
	for i := range sm.Entries {
		e := sm.Entries[i]
		if e.ID != id {
			continue
		}
		if e.Kind != reducer.EntryThinking && e.Kind != reducer.EntryToolCall {
			return false
		}
		c := *sm
		c.Entries = append([]reducer.Entry(nil), sm.Entries...)
		c.Entries[i].Expanded = !c.Entries[i].Expanded
		m.state.Sessions[sid] = &c
		return true
	}
	return false
}

func (m *Model) placeComposerCaret(v tea.MouseClickMsg) {
	sid := m.activeSessionID()
	draft := m.draftOf(sid)
	if draft == "" {
		m.setCursor(sid, 0)
		return
	}
	width := clampInt(m.size.Width, minWidth, maxWidth)
	height := clampInt(m.size.Height, minHeight, maxHeight)
	boxed := boxedComposerFits(width, height, m.composerTop)
	origin := composerTextOriginX(width, boxed)
	lineIdx := 0
	if boxed {
		lineIdx = v.Y - (m.composerTop + 1)
	} else {
		lineIdx = v.Y - (m.composerTop + 1)
	}
	if lineIdx < 0 {
		lineIdx = 0
	}
	lines := strings.Split(draft, "\n")
	if lineIdx >= len(lines) {
		lineIdx = len(lines) - 1
	}
	avail := composerContentWidth(width) - 2
	if !boxed {
		avail = maxInt(width-2, 1)
	}
	cursor := m.cursorOf(sid)
	cursorLine, cursorCol := composerCursorLineCol(draft, cursor)
	show := m.promptFocused && lineIdx == cursorLine
	col := cursorCol
	if !show {
		col = len([]rune(lines[lineIdx]))
	}
	start := composerLineScrollStart(lines[lineIdx], avail, col, show)
	vis := string([]rune(lines[lineIdx])[start:])
	idx := start + runeIndexAtDisplayCol(vis, v.X-origin)
	off := 0
	for i := 0; i < lineIdx; i++ {
		off += len([]rune(lines[i])) + 1
	}
	m.setCursor(sid, off+idx)
}

func (m *Model) placeDashboardCaret(v tea.MouseClickMsg) {
	if m.dashSearch || m.dashDraft == "" {
		m.setDashCursor(len([]rune(m.dashDraft)))
		return
	}
	width := clampInt(m.size.Width, minWidth, maxWidth)
	height := clampInt(m.size.Height, minHeight, maxHeight)
	boxed := boxedComposerFits(width, height, m.composerTop)
	origin := composerTextOriginX(width, boxed)
	avail := composerContentWidth(width) - 2
	if !boxed {
		avail = maxInt(width-2, 1)
	}
	start := composerLineScrollStart(m.dashDraft, avail, m.dashCursorOf(), true)
	vis := string([]rune(m.dashDraft)[start:])
	m.setDashCursor(start + runeIndexAtDisplayCol(vis, v.X-origin))
}

func composerCursorLineCol(draft string, cursor int) (int, int) {
	rawLines := strings.Split(draft, "\n")
	remaining := cursor
	for i, line := range rawLines {
		n := len([]rune(line))
		if remaining <= n {
			return i, remaining
		}
		remaining -= n + 1
		if i == len(rawLines)-1 {
			return i, n
		}
	}
	return 0, 0
}
