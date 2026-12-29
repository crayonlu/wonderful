package app

import (
	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/reducer"
)

// Update implements tea.Model and emits tea.ClearScreen whenever the top-level
// view changes (issue 0856 §3.5). Bubble Tea's differential renderer can leave
// glyphs from the previous view on a real PTY even when every row is painted
// with an opaque theme background.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	_, cmd := m.update(msg)
	return m, tea.Batch(m.viewClearCmd(), cmd)
}

// viewClearCmd consumes the pending view-change clear and returns tea.ClearScreen
// as a Cmd so Bubble Tea clears the screen before the next frame is rendered.
func (m *Model) viewClearCmd() tea.Cmd {
	if !m.viewClearPending {
		return nil
	}
	m.viewClearPending = false
	return tea.ClearScreen
}

// markViewChange records a full screen clear whenever the top-level view flips.
func (m *Model) markViewChange(prev, next reducer.ViewKind) {
	if prev == next {
		return
	}
	m.viewClearPending = true
}

// PendingClearScreen reports whether a view change requested a screen clear
// (0856 test seam).
func (m *Model) PendingClearScreen() bool { return m.viewClearPending }
