package app

import tea "charm.land/bubbletea/v2"

// handleStashKey implements Ctrl+S / Alt+S draft stash while the session prompt
// is focused (issue 0865).
func (m *Model) handleStashKey(k tea.KeyPressMsg) bool {
	if m.stateViewSessionPrompt() && (isCtrlKey(k, "s") || isAltKey(k, "s")) {
		sid := m.activeSessionID()
		if sid == "" {
			return true
		}
		restored := m.drafts.Stash(sid)
		m.setDraft(sid, m.drafts.Get(sid))
		if restored {
			m.setCursor(sid, len([]rune(m.draftOf(sid))))
		} else {
			m.setCursor(sid, 0)
		}
		return true
	}
	return false
}

func (m *Model) stateViewSessionPrompt() bool {
	return m.promptFocused && m.helpOpen == false && m.picker == nil &&
		m.perm == nil && m.ask == nil && m.plan == nil && m.rewind == nil
}

// restoreStash puts a chord-stashed draft back after the next prompt is sent.
func (m *Model) restoreStash(sid string) {
	text, ok := m.drafts.PopStash(sid)
	if !ok {
		return
	}
	m.setDraft(sid, text)
	m.setCursor(sid, len([]rune(text)))
}

func isAltKey(k tea.KeyPressMsg, name string) bool {
	return k.Mod&tea.ModAlt != 0 && (k.String() == "alt+"+name || string(k.Code) == name)
}
