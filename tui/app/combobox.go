package app

import (
	"strings"

	tea "charm.land/bubbletea/v2"
)

// applyArgPalette applies the highlighted closed-set argument candidate, or
// submits the typed slash line (which handles empty args and custom values).
func (m *Model) applyArgPalette(sid string, execute bool) tea.Cmd {
	if m.argBox == nil {
		m.closePalette()
		return nil
	}
	if execute {
		items := m.argBox.filtered()
		if m.paletteSelected >= 0 && m.paletteSelected < len(items) {
			cmd := m.pickerSubmit(&pickerModal{Kind: m.argBox.Kind, SessionID: sid}, items[m.paletteSelected])
			m.consumeDraft(sid)
			m.closePalette()
			return cmd
		}
		m.closePalette()
		return m.submitPrompt(sid)
	}
	fields := strings.Fields(m.draftOf(sid))
	cmd := ""
	if len(fields) > 0 {
		cmd = fields[0]
	}
	items := m.argBox.filtered()
	if m.paletteSelected >= 0 && m.paletteSelected < len(items) {
		updated := cmd + " " + items[m.paletteSelected].ID
		m.setDraft(sid, updated)
		m.setCursor(sid, len([]rune(updated)))
		m.closePalette()
		return nil
	}
	if filter := strings.TrimSpace(m.argBox.Filter); filter != "" {
		updated := cmd + " " + filter
		m.setDraft(sid, updated)
		m.setCursor(sid, len([]rune(updated)))
	}
	m.closePalette()
	return nil
}
