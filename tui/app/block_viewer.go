package app

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/crayonlu/wonderful/tui/reducer"
	"github.com/crayonlu/wonderful/tui/textutil"
)

// latestBlockText returns the newest non-empty thinking, assistant or tool text.
func latestBlockText(sm *reducer.SessionModel) string {
	if sm == nil {
		return ""
	}
	for i := len(sm.Entries) - 1; i >= 0; i-- {
		e := sm.Entries[i]
		switch e.Kind {
		case reducer.EntryAssistantText, reducer.EntryThinking:
			if strings.TrimSpace(e.Text) != "" {
				return e.Text
			}
		case reducer.EntryToolCall:
			text := e.Text
			if strings.TrimSpace(text) == "" {
				text = e.Title
			}
			if strings.TrimSpace(text) == "" {
				text = e.RawOutput
			}
			if strings.TrimSpace(text) != "" {
				return text
			}
		}
	}
	return ""
}

func (m *Model) openBlockViewer(sid string) {
	m.blockViewerOpen = true
	m.blockViewerText = latestBlockText(m.state.Sessions[sid])
	m.blockViewerScroll = 0
	m.closePalette()
}

func (m *Model) closeBlockViewer() {
	m.blockViewerOpen = false
	m.blockViewerText = ""
	m.blockViewerScroll = 0
}

func (m *Model) handleBlockViewerKey(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	s := k.String()
	switch s {
	case "esc", "v":
		m.closeBlockViewer()
		return m, nil
	case "up", "k":
		m.blockViewerScroll = maxInt(m.blockViewerScroll-1, 0)
		return m, nil
	case "down", "j":
		m.blockViewerScroll++
		return m, nil
	case "pgup":
		m.blockViewerScroll = maxInt(m.blockViewerScroll-8, 0)
		return m, nil
	case "pgdown":
		m.blockViewerScroll += 8
		return m, nil
	}
	if printable(k) == "v" {
		m.closeBlockViewer()
	}
	return m, nil
}

func wrapBlockViewerLines(text string, inner int) []string {
	if inner < 1 {
		inner = 1
	}
	raw := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	wrapped := make([]string, 0, len(raw))
	for _, line := range raw {
		if line == "" {
			wrapped = append(wrapped, "")
			continue
		}
		wrapped = append(wrapped, strings.Split(ansi.Hardwrap(line, inner, true), "\n")...)
	}
	return wrapped
}

// renderBlockViewerLines fills the session screen with the latest block text.
func (m *Model) renderBlockViewerLines(width, height int) []string {
	th := m.cfg.Theme
	pad := m.layoutPad(width)
	inner := m.contentWidth(width)
	out := make([]string, height)
	out[0] = insetLine(paint(th, "accent", true, textutil.Truncate("◆ Block", inner)), pad, width)
	if height > 1 {
		out[1] = insetLine(horizontalRule(th, inner, ""), pad, width)
	}
	body := wrapBlockViewerLines(m.blockViewerText, inner)
	viewH := maxInt(height-3, 1)
	maxScroll := maxInt(len(body)-viewH, 0)
	if m.blockViewerScroll < 0 {
		m.blockViewerScroll = 0
	}
	if m.blockViewerScroll > maxScroll {
		m.blockViewerScroll = maxScroll
	}
	start := m.blockViewerScroll
	row := 2
	for i := start; i < len(body) && row < height-1; i++ {
		out[row] = insetLine(textutil.Truncate(body[i], inner), pad, width)
		row++
	}
	m.composerTop = height - 1
	return finalizeScreen(out, width, height)
}
