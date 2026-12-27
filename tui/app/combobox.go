package app

import (
	"os"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/theme"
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

func (m *Model) cycleTheme() {
	idx := 0
	for i, candidate := range themeCycle {
		if candidate == m.themeName {
			idx = i + 1
			break
		}
	}
	if idx >= len(themeCycle) {
		idx = 0
	}
	m.applyTheme(themeCycle[idx])
}

// applyTheme selects one named palette from the closed theme set and updates
// the footer label and quantized colours in memory.
func (m *Model) applyTheme(name string) bool {
	want := strings.ToLower(strings.TrimSpace(name))
	canonical := ""
	for _, candidate := range themeCycle {
		if strings.EqualFold(candidate, want) {
			canonical = candidate
			break
		}
	}
	if canonical == "" {
		return false
	}
	t, ok := theme.ByName(canonical)
	if !ok {
		return false
	}
	m.themeName = canonical
	m.uiConfig.UI.Theme = canonical
	m.cfg.Theme = theme.Quantize(t, theme.DetectLevel(os.Getenv))
	return true
}
