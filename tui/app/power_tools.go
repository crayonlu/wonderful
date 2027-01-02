package app

import (
	"fmt"
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/reducer"
	"github.com/crayonlu/wonderful/tui/textutil"
	"github.com/crayonlu/wonderful/tui/transcript"
)

// allCardsExpanded reports whether every tool_call and thinking card of the
// session is expanded (and at least one such card exists).
func (m *Model) allCardsExpanded(sid string) bool {
	sm := m.state.Sessions[sid]
	if sm == nil {
		return false
	}
	found, all := false, true
	for i := range sm.Entries {
		switch sm.Entries[i].Kind {
		case reducer.EntryToolCall, reducer.EntryThinking:
			found = true
			if !sm.Entries[i].Expanded {
				all = false
			}
		}
	}
	return found && all
}

// toggleAllCards flips Expanded on every tool_call and thinking entry through
// the pure reducer message and drops the layout cache so diffs re-render.
func (m *Model) toggleAllCards() tea.Cmd {
	sid := m.activeSessionID()
	if sid == "" {
		return nil
	}
	expanded := !m.allCardsExpanded(sid)
	m.reduce(reducer.SetAllExpandedMsg{SessionID: sid, Expanded: expanded})
	if sm := m.state.Sessions[sid]; sm != nil {
		for i := range sm.Entries {
			m.recordToolToggle(sm, sm.Entries[i].ID, expanded)
		}
	}
	m.cache = m.newTranscriptCache()
	if expanded {
		m.setNotice("Expanded all tool cards")
	} else {
		m.setNotice("Collapsed all tool cards")
	}
	return nil
}

// toggleThinkingCards flips Expanded on thinking entries only and stops
// follow-tail so a long reasoning block stays readable (issue 0867).
func (m *Model) toggleThinkingCards() tea.Cmd {
	sid := m.activeSessionID()
	if sid == "" {
		return nil
	}
	sm := m.state.Sessions[sid]
	if sm == nil {
		return nil
	}
	found, all := false, true
	for i := range sm.Entries {
		if sm.Entries[i].Kind != reducer.EntryThinking {
			continue
		}
		found = true
		if !sm.Entries[i].Expanded {
			all = false
		}
	}
	if !found {
		return nil
	}
	expanded := !all
	m.reduce(reducer.SetThinkingExpandedMsg{SessionID: sid, Expanded: expanded})
	m.cache = m.newTranscriptCache()
	if expanded {
		width := m.transcriptWrapWidth(clampInt(m.size.Width, minWidth, maxWidth))
		total := transcript.EstimateTotalHeight(sm, width, m.cache)
		m.scrollTop = max(total-m.sessionViewportHeight(), 0)
		m.followTail = false
		m.setNotice("Expanded thinking")
	} else {
		m.setNotice("Collapsed thinking")
	}
	return nil
}

// openSearch activates the inline Ctrl+F transcript search bar (0842).
func (m *Model) openSearch() {
	if !m.searchActive {
		m.searchPrevPromptFocus = m.promptFocused
		m.searchPrevScrollTop = m.scrollTop
		m.searchPrevFollowTail = m.followTail
	}
	m.searchActive = true
	m.searchQuery = ""
	m.searchMatches = nil
	m.searchIndex = 0
	m.promptFocused = false
	m.closePalette()
	m.recomputeSearchMatches()
}

func (m *Model) closeSearch() {
	restoreFocus, prevScroll, prevFollow := m.searchPrevPromptFocus, m.searchPrevScrollTop, m.searchPrevFollowTail
	m.searchActive = false
	m.searchQuery = ""
	m.searchMatches = nil
	m.searchIndex = 0
	m.promptFocused = restoreFocus
	m.followTail = prevFollow
	if !prevFollow {
		m.scrollTop = prevScroll
	}
}

// recomputeSearchMatches scans the laid-out transcript lines case-insensitively
// and jumps to the first match.
func (m *Model) recomputeSearchMatches() {
	m.searchMatches = nil
	m.searchIndex = 0
	q := strings.ToLower(m.searchQuery)
	if q == "" {
		return
	}
	sm := m.state.Sessions[m.activeSessionID()]
	if sm == nil {
		return
	}
	width := m.transcriptWrapWidth(clampInt(m.size.Width, minWidth, maxWidth))
	lines := transcript.LayoutTranscript(sm, width, m.cache)
	for i, l := range lines {
		if strings.Contains(strings.ToLower(l.Text), q) {
			m.searchMatches = append(m.searchMatches, i)
		}
	}
	m.jumpSearchMatch()
}

func (m *Model) jumpSearchMatch() {
	if len(m.searchMatches) == 0 {
		return
	}
	m.searchIndex = clampInt(m.searchIndex, 0, len(m.searchMatches)-1)
	m.scrollTop = m.searchMatches[m.searchIndex]
	m.followTail = false
}

func (m *Model) cycleSearchMatch(dir int) {
	n := len(m.searchMatches)
	if n == 0 {
		return
	}
	m.searchIndex = (m.searchIndex + dir + n) % n
	m.jumpSearchMatch()
}

func isShiftEnter(k tea.KeyPressMsg) bool {
	if k.Mod&tea.ModShift == 0 {
		return false
	}
	return k.String() == "shift+enter" || k.String() == "enter" || k.Code == tea.KeyEnter
}

func (m *Model) handleSearchKey(k tea.KeyPressMsg) tea.Cmd {
	s := k.String()
	switch {
	case s == "esc", s == "ctrl+f":
		m.closeSearch()
		return nil
	case isShiftEnter(k), s == "up":
		m.cycleSearchMatch(-1)
		return nil
	case s == "enter", s == "down":
		m.cycleSearchMatch(+1)
		return nil
	case s == "backspace":
		r := []rune(m.searchQuery)
		if len(r) > 0 {
			m.searchQuery = string(r[:len(r)-1])
		}
		m.recomputeSearchMatches()
		return nil
	}
	if text := printable(k); text != "" {
		m.searchQuery += text
		m.recomputeSearchMatches()
	}
	return nil
}

// highlightSearchLine highlights every query span on the styled line without
// stripping syntax colors or code gutters: current match gets reverse video,
// other matches get underline.
func highlightSearchLine(styled, plain, query string, active bool) string {
	if query == "" || plain == "" {
		return styled
	}
	type span struct{ start, end int }
	lowerText, lowerQuery := strings.ToLower(plain), strings.ToLower(query)
	var spans []span
	for off := 0; off+len(lowerQuery) <= len(lowerText); {
		idx := strings.Index(lowerText[off:], lowerQuery)
		if idx < 0 {
			break
		}
		bStart := off + idx
		bEnd := bStart + len(lowerQuery)
		spans = append(spans, span{start: len([]rune(lowerText[:bStart])), end: len([]rune(lowerText[:bEnd]))})
		off = bEnd
	}
	if len(spans) == 0 {
		return styled
	}
	openSGR, closeSGR := "\x1b[4m", "\x1b[24m"
	if active {
		openSGR, closeSGR = "\x1b[7m", "\x1b[27m"
	}
	var b strings.Builder
	col, si := 0, 0
	openSpan := false
	inEscape := false
	escBuf := ""
	flushEsc := func() {
		b.WriteString(escBuf)
		if openSpan {
			b.WriteString(openSGR)
		}
		escBuf = ""
	}
	escKind := byte(0)
	for i := 0; i < len(styled); {
		ch := styled[i]
		if inEscape {
			escBuf += string(ch)
			i++
			if escKind == ']' {
				if ch == 0x07 || (ch == '\\' && strings.HasSuffix(escBuf, "\x1b\\")) {
					inEscape = false
					flushEsc()
				}
			} else if (ch >= '@' && ch <= '~') && len(escBuf) > 2 {
				inEscape = false
				flushEsc()
			}
			continue
		}
		if ch == 0x1b && i+1 < len(styled) {
			if si < len(spans) && col >= spans[si].start && openSpan {
				b.WriteString(closeSGR)
				openSpan = false
			}
			inEscape, escBuf = true, "\x1b"
			escKind = styled[i+1]
			escBuf = "\x1b" + string(escKind)
			i += 2
			continue
		}
		r, size := utf8.DecodeRuneInString(styled[i:])
		w := textutil.Width(string(r))
		for si < len(spans) && col >= spans[si].end {
			si++
		}
		if si < len(spans) && col >= spans[si].start && col < spans[si].end && !openSpan {
			b.WriteString(openSGR)
			openSpan = true
		}
		b.WriteRune(r)
		col += w
		i += size
	}
	if openSpan {
		b.WriteString(closeSGR)
	}
	return b.String()
}

func (m *Model) renderSearchBar(width int) string {
	cur := 0
	total := len(m.searchMatches)
	if total > 0 {
		cur = m.searchIndex + 1
	}
	label := fmt.Sprintf("Find: %s▏  %d/%d", m.searchQuery, cur, total)
	return paint(m.cfg.Theme, "needs_input", true, textutil.Truncate(label, width))
}

func (m *Model) searchMatchSet() map[int]bool {
	out := make(map[int]bool, len(m.searchMatches))
	for _, i := range m.searchMatches {
		out[i] = true
	}
	return out
}
