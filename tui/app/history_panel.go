package app

import (
	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/textutil"
)

func (m *Model) openHistoryPanel(sid string) bool {
	h := m.drafts.History(sid)
	if len(h) == 0 {
		return false
	}
	m.historyPrevDraft = m.draftOf(sid)
	m.historyOpen = true
	m.historyIndex = len(h) - 1
	m.setDraftFromHistory(sid, h[m.historyIndex])
	m.closePalette()
	return true
}

// closeHistoryPanel closes the panel. When restorePrev is true (Esc, backdrop,
// Ctrl+C, walking past newest) it restores the draft present before browsing.
func (m *Model) closeHistoryPanel(sid string, restorePrev bool) {
	prev := m.historyPrevDraft
	m.historyOpen = false
	m.historyIndex = 0
	if restorePrev {
		m.setDraft(sid, prev)
		m.setCursor(sid, len([]rune(prev)))
	}
}

func (m *Model) handleHistoryKey(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	sid := m.activeSessionID()
	h := m.drafts.History(sid)
	switch k.String() {
	case "esc":
		m.closeHistoryPanel(sid, true)
		return m, nil
	case "enter":
		m.closeHistoryPanel(sid, false)
		return m, nil
	case "up":
		if m.historyIndex > 0 {
			m.historyIndex--
			m.setDraftFromHistory(sid, h[m.historyIndex])
		}
		return m, nil
	case "down":
		if m.historyIndex+1 < len(h) {
			m.historyIndex++
			m.setDraftFromHistory(sid, h[m.historyIndex])
			return m, nil
		}
		m.closeHistoryPanel(sid, true)
		return m, nil
	}
	if text := printable(k); text != "" {
		m.closeHistoryPanel(sid, false)
		m.insertRune(sid, text)
		return m, m.refreshPalette(sid)
	}
	return m, nil
}

func historyVisibleStart(index, width, height int) int {
	_, vPad := modalPadding(width, height)
	maxRows := maxInt(height-10-2*vPad, 1)
	if index >= maxRows {
		return index - maxRows + 1
	}
	return 0
}

func (m *Model) renderHistoryOverlay(width, height int) []string {
	sid := m.activeSessionID()
	items := m.drafts.History(sid)
	th := m.cfg.Theme
	inner := modalContentWidth(width)
	body := []string{paint(th, "accent", true, "Prompt history"), ""}
	start := 0
	_, vPad := modalPadding(width, height)
	maxRows := maxInt(height-10-2*vPad, 1)
	if m.historyIndex >= maxRows {
		start = m.historyIndex - maxRows + 1
	}
	for i := start; i < len(items) && i < start+maxRows; i++ {
		selected := i == m.historyIndex
		mark := "  "
		if selected {
			mark = paint(th, "accent", true, "▌ ")
		}
		text := items[i]
		if selected {
			text = paint(th, "accent", true, text)
		} else {
			text = paint(th, "", false, text)
		}
		body = append(body, textutil.Truncate(mark+text, inner))
	}
	return frameModal(th, "history", "accent", body, width, height, m.composerTop)
}
