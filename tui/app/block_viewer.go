package app

import (
	"strings"

	tea "charm.land/bubbletea/v2"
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
	m.closePalette()
}

func (m *Model) closeBlockViewer() {
	m.blockViewerOpen = false
	m.blockViewerText = ""
}

func (m *Model) handleBlockViewerKey(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	s := k.String()
	if s == "esc" || s == "v" || printable(k) == "v" {
		m.closeBlockViewer()
	}
	return m, nil
}

// renderBlockViewerLines fills the session screen with the latest block text.
func (m *Model) renderBlockViewerLines(width, height int) []string {
	th := m.cfg.Theme
	out := make([]string, height)
	out[0] = paint(th, "accent", true, textutil.Truncate("Block", width))
	body := strings.Split(m.blockViewerText, "\n")
	row := 1
	for _, line := range body {
		if row >= height-1 {
			break
		}
		out[row] = textutil.Truncate(line, width)
		row++
	}
	if height > 1 {
		out[height-1] = paint(th, "muted", false, textutil.Truncate("Esc close", width))
	}
	return finalizeScreen(out, width, height)
}
