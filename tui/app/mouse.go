package app

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/planreview"
	"github.com/crayonlu/wonderful/tui/prompt"
	"github.com/crayonlu/wonderful/tui/reducer"
)

func (m *Model) decisionOpen() bool {
	return m.perm != nil || m.ask != nil || m.plan != nil
}

func (m *Model) overlayCapturesMouse() bool {
	return m.helpOpen || m.settings != nil || m.imgViewer != nil || m.perm != nil || m.ask != nil || m.plan != nil ||
		m.rewind != nil || m.picker != nil || m.historyOpen ||
		m.queueOpen || m.todosOpen || m.blockViewerOpen ||
		m.paletteKind != paletteNone
}

func (m *Model) handleOverlayWheel(dir int) bool {
	switch {
	case m.helpOpen:
		m.scrollHelp(dir)
		return true
	case m.settings != nil:
		m.settings.Move(dir)
		return true
	case m.paletteKind != paletteNone && !m.decisionOpen():
		m.movePaletteSelection(dir)
		return true
	case m.picker != nil && !m.decisionOpen():
		m.movePickerSelection(dir)
		return true
	case m.perm != nil:
		// Wheel scrolls long command/path details rather than moving selection
		// away from the option the user was reading.
		m.perm.ScrollOffset = max(m.perm.ScrollOffset+dir, 0)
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
	case m.queueOpen || m.todosOpen:
		return true
	}
	return false
}

func (m *Model) paletteCount() int {
	n := len(m.palette)
	if m.paletteKind == paletteAt {
		n = len(m.atCands)
	}
	if m.paletteKind == paletteArg && m.argBox != nil {
		n = len(m.argBox.filtered())
	}
	return n
}

func (m *Model) movePaletteSelection(dir int) {
	n := m.paletteCount()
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
	if m.paletteKind != paletteNone && !m.decisionOpen() && !m.helpOpen {
		return m.handlePaletteClick(v), true
	}
	if !m.overlayCapturesMouse() {
		return nil, false
	}
	if m.settings != nil {
		return m.handleSettingsMouseClick(v), true
	}
	if m.imgViewer != nil {
		return m.handleImageViewerClick(v), true
	}
	if m.blockViewerOpen && !m.decisionOpen() && !m.helpOpen {
		return nil, true
	}
	if m.modalBounds.contains(v.X, v.Y) {
		if m.size.Width >= 30 && (v.X == m.modalBounds.X || v.X == m.modalBounds.X+m.modalBounds.W-1) {
			return nil, true
		}
		if idx, ok := m.modalRowY[v.Y]; ok {
			return m.clickModalRow(idx), true
		}
		return nil, true
	}
	return m.dismissOverlayFromBackdrop(), true
}

func (m *Model) handlePaletteClick(v tea.MouseClickMsg) tea.Cmd {
	if m.paletteBounds.contains(v.X, v.Y) {
		idx, ok := m.paletteRowY[v.Y]
		if !ok {
			return nil
		}
		m.paletteSelected = idx
		sid := m.activeSessionID()
		if m.state.View == reducer.ViewDashboard {
			sid = ""
		}
		return m.applyPalette(sid, true)
	}
	height := clampInt(m.size.Height, minHeight, maxHeight)
	composerTop := m.composerTop
	if composerTop <= 0 {
		composerTop = maxInt(height-4, 2)
	}
	sid := m.activeSessionID()
	draft := m.draftOf(sid)
	if m.state.View == reducer.ViewSession && v.Y >= composerTop && v.Y < height-1 {
		m.placeComposerCaret(v)
		m.promptFocused = true
		if strings.HasPrefix(draft, "/") || strings.HasPrefix(draft, "@") {
			return m.refreshPalette(sid)
		}
	}
	m.dismissPaletteLikeEsc()
	return nil
}

func (m *Model) dismissPaletteLikeEsc() {
	sid := m.activeSessionID()
	if m.palettePrevDraftSet {
		m.restorePalettePrevDraft(sid)
		return
	}
	// Bare trigger popups drop their bare trigger on backdrop click (0853);
	// typed filters like /mod keep their draft text and only close the popup.
	if (m.paletteKind == paletteSlash && m.draftOf(sid) == "/") ||
		(m.paletteKind == paletteAt && m.draftOf(sid) == "@") {
		m.setDraft(sid, "")
	}
	m.closePalette()
}

func (m *Model) clickModalRow(idx int) tea.Cmd {
	switch {
	case m.helpOpen:
		return nil
	case m.settings != nil:
		return m.handleSettingsClick(idx)
	case m.picker != nil && !m.decisionOpen():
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
		if m.perm.Selected != idx {
			m.perm.Selected = idx
			return nil
		}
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
	if q.AllowCustom && idx == len(q.Options) {
		m.ask.Highlight = idx
		m.ask.CustomActive = true
		return nil
	}
	if idx < 0 || idx >= len(q.Options) {
		return nil
	}
	m.ask.CustomActive = false
	if !q.MultiSelect && m.ask.Highlight == idx && m.ask.Checked[m.ask.Page][idx] {
		return m.handleAskKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	}
	m.ask.Highlight = idx
	next, _ := prompt.HandleAskKey(*m.ask, prompt.Key{Kind: prompt.KeySpace})
	m.ask = &next
	return nil
}

func (m *Model) dismissOverlayFromBackdrop() tea.Cmd {
	switch {
	case m.helpOpen:
		m.closeHelp()
	case m.settings != nil:
		m.closeSettings()
	case m.imgViewer != nil:
		m.imgViewer = nil
	case m.picker != nil && !m.decisionOpen():
		m.picker = nil
	case m.historyOpen && !m.decisionOpen():
		m.closeHistoryPanel(m.activeSessionID(), true)
	case m.queueOpen && !m.decisionOpen():
		m.queueOpen = false
	case m.todosOpen && !m.decisionOpen():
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
	if strings.Count(draft, "\n") > prompt.PasteLineThreshold {
		return // the collapsed paste label doesn't correspond to editable cells
	}
	lines, row, col, offset := composerWindow(draft, m.cursorOf(sid))
	target := clampInt(v.Y-m.composerTop-1, 0, len(lines)-1)
	for _, line := range lines[:target] {
		offset += len([]rune(line)) + 1
	}
	idx := m.composerRuneAtX(lines[target], col, m.promptFocused && target == row, v.X, width, boxed)
	m.setCursor(sid, offset+idx)
}

func (m *Model) placeDashboardCaret(v tea.MouseClickMsg) {
	if m.dashSearch || m.dashDraft == "" {
		m.setDashCursor(len([]rune(m.dashDraft)))
		return
	}
	width := clampInt(m.size.Width, minWidth, maxWidth)
	height := clampInt(m.size.Height, minHeight, maxHeight)
	boxed := boxedComposerFits(width, height, m.composerTop)
	m.setDashCursor(m.composerRuneAtX(m.dashDraft, m.dashCursorOf(), true, v.X, width, boxed))
}
