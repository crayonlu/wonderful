package app

import (
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
)

// cursorOf returns the rune cursor position for sid, clamped to the draft.
func (m *Model) cursorOf(sid string) int {
	if m.cursorPos == nil {
		m.cursorPos = map[string]int{}
	}
	pos := m.cursorPos[sid]
	r := []rune(m.draftOf(sid))
	if pos < 0 {
		return 0
	}
	if pos > len(r) {
		return len(r)
	}
	return pos
}

func (m *Model) setCursor(sid string, pos int) {
	if m.cursorPos == nil {
		m.cursorPos = map[string]int{}
	}
	r := []rune(m.draftOf(sid))
	m.cursorPos[sid] = clampInt(pos, 0, len(r))
}

// insertRuneAt inserts printable text at the current rune cursor.
func (m *Model) insertRuneAt(sid, text string) {
	if text == "" {
		return
	}
	r := []rune(m.draftOf(sid))
	pos := m.cursorOf(sid)
	ins := []rune(text)
	out := make([]rune, 0, len(r)+len(ins))
	out = append(out, r[:pos]...)
	out = append(out, ins...)
	out = append(out, r[pos:]...)
	m.setDraft(sid, string(out))
	m.setCursor(sid, pos+len(ins))
}

func (m *Model) backspaceAt(sid string) {
	r := []rune(m.draftOf(sid))
	pos := m.cursorOf(sid)
	if pos <= 0 {
		return
	}
	out := append([]rune(nil), r[:pos-1]...)
	out = append(out, r[pos:]...)
	m.setDraft(sid, string(out))
	m.setCursor(sid, pos-1)
}

func (m *Model) deleteAt(sid string) {
	r := []rune(m.draftOf(sid))
	pos := m.cursorOf(sid)
	if pos >= len(r) {
		return
	}
	out := append([]rune(nil), r[:pos]...)
	out = append(out, r[pos+1:]...)
	m.setDraft(sid, string(out))
	m.setCursor(sid, pos)
}

func (m *Model) deleteWordAt(sid string) {
	r := []rune(m.draftOf(sid))
	pos := m.cursorOf(sid)
	if pos <= 0 {
		return
	}
	i := pos
	for i > 0 && unicode.IsSpace(r[i-1]) {
		i--
	}
	for i > 0 && !unicode.IsSpace(r[i-1]) {
		i--
	}
	out := append([]rune(nil), r[:i]...)
	out = append(out, r[pos:]...)
	m.setDraft(sid, string(out))
	m.setCursor(sid, i)
}

func (m *Model) deleteBeforeCursor(sid string) {
	r := []rune(m.draftOf(sid))
	pos := m.cursorOf(sid)
	if pos <= 0 {
		return
	}
	m.setDraft(sid, string(r[pos:]))
	m.setCursor(sid, 0)
}

func (m *Model) deleteToEndOfLine(sid string) {
	r := []rune(m.draftOf(sid))
	pos := m.cursorOf(sid)
	if pos >= len(r) {
		return
	}
	end := len(r)
	for i := pos; i < len(r); i++ {
		if r[i] == '\n' {
			end = i
			break
		}
	}
	m.setDraft(sid, string(r[:pos])+string(r[end:]))
	m.setCursor(sid, pos)
}

func (m *Model) insertNewlineAt(sid string) { m.insertRuneAt(sid, "\n") }

// editPromptKey applies cursor-aware editing actions shared by CtxPrompt and
// CtxAutocomplete. It reports whether the key was consumed.
func (m *Model) editPromptKey(sid string, k tea.KeyPressMsg, act keyAction) bool {
	switch act {
	case actCursorLeft:
		m.setCursor(sid, m.cursorOf(sid)-1)
	case actCursorRight:
		m.setCursor(sid, m.cursorOf(sid)+1)
	case actCursorHome:
		m.setCursor(sid, 0)
	case actCursorEnd:
		m.setCursor(sid, len([]rune(m.draftOf(sid))))
	case actBackspace:
		m.backspaceAt(sid)
	case actDeleteForward:
		m.deleteAt(sid)
	case actDeleteWord:
		m.deleteWordAt(sid)
	case actClearLine:
		m.deleteBeforeCursor(sid)
	case actDeleteToEnd:
		m.deleteToEndOfLine(sid)
	case actNewline:
		m.insertNewlineAt(sid)
	case actInsertRune:
		m.insertRuneAt(sid, printable(k))
	default:
		return false
	}
	return true
}

// isHelpKey reports whether a key is the literal '?' character.
func isHelpKey(k tea.KeyPressMsg) bool {
	return printable(k) == "?" && k.String() != "shift+?"
}

func trimSlashHelp(text string) (string, bool) {
	s := strings.TrimSpace(text)
	if !strings.HasPrefix(s, "/") {
		return "", false
	}
	name := s[1:]
	if i := strings.IndexAny(name, " \t"); i >= 0 {
		name = name[:i]
	}
	return name, strings.EqualFold(name, "help") || strings.EqualFold(name, "?")
}
