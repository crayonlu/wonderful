package app

import (
	tea "charm.land/bubbletea/v2"
)

// handlePromptVimNormal implements Vim Normal-mode editing in the prompt when
// [keys] vim = "all". Insert mode is entered with i/a/A/o/O; Esc returns to
// scrollback focus (and resets to Insert for the next focus).
func (m *Model) handlePromptVimNormal(sid string, k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if isSubmitKey(k) && k.String() == "enter" {
		m.promptVimNormal = false
		return m, m.submitPrompt(sid)
	}
	s := k.String()
	r := []rune(m.draftOf(sid))
	pos := m.cursorOf(sid)
	switch s {
	case "i":
		m.promptVimNormal = false
	case "a":
		m.setCursor(sid, min(pos+1, len(r)))
		m.promptVimNormal = false
	case "A", "shift+a":
		m.setCursor(sid, len(r))
		m.promptVimNormal = false
	case "o":
		m.setCursor(sid, len(r))
		m.insertNewlineAt(sid)
		m.promptVimNormal = false
	case "O", "shift+o":
		start := 0
		for i := min(pos, len(r)) - 1; i >= 0; i-- {
			if r[i] == '\n' {
				start = i + 1
				break
			}
		}
		m.setCursor(sid, start)
		m.insertNewlineAt(sid)
		m.setCursor(sid, start)
		m.promptVimNormal = false
	case "h", "left":
		m.setCursor(sid, pos-1)
	case "l", "right":
		m.setCursor(sid, pos+1)
	case "j", "down":
		m.moveCursorVertical(sid, 1)
	case "k", "up":
		m.moveCursorVertical(sid, -1)
	case "0", "home":
		for pos > 0 && r[pos-1] != '\n' {
			pos--
		}
		m.setCursor(sid, pos)
	case "$", "end":
		for pos < len(r) && r[pos] != '\n' {
			pos++
		}
		m.setCursor(sid, pos)
	case "w":
		for pos < len(r) && !isWordSpace(r[pos]) {
			pos++
		}
		for pos < len(r) && isWordSpace(r[pos]) {
			pos++
		}
		m.setCursor(sid, pos)
	case "b":
		for pos > 0 && isWordSpace(r[pos-1]) {
			pos--
		}
		for pos > 0 && !isWordSpace(r[pos-1]) {
			pos--
		}
		m.setCursor(sid, pos)
	case "x":
		m.setCursor(sid, min(pos+1, len(r)))
		m.backspaceAt(sid)
	case "esc":
		m.promptVimNormal = false
		m.promptFocused = false
		m.closePalette()
	default:
		// Unrecognized Normal-mode keys never leak into the draft.
	}
	return m, m.refreshPalette(sid)
}

func isWordSpace(r rune) bool {
	return r == ' ' || r == '\n' || r == '\t' || r == '\r'
}
