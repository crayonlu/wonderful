package app

import tea "charm.land/bubbletea/v2"

const shellCommandPrefix = "Run this shell command: "

// enterShellMode switches an empty focused session prompt into shell mode (0877).
func (m *Model) enterShellMode() {
	m.shellMode = true
	m.closePalette()
}

func (m *Model) exitShellMode() {
	m.shellMode = false
}

// handleShellBang reports whether an empty focused prompt consumed `!` as the
// shell-mode trigger. Non-empty drafts keep `!` as a normal character.
func (m *Model) handleShellBang(sid string, k tea.KeyPressMsg) bool {
	if !m.shellMode && m.promptFocused && m.draftOf(sid) == "" &&
		m.paletteKind == paletteNone && printable(k) == "!" {
		m.enterShellMode()
		return true
	}
	return false
}

func (m *Model) shellSubmitText(text string) string {
	if !m.shellMode {
		return text
	}
	m.exitShellMode()
	return shellCommandPrefix + text
}
