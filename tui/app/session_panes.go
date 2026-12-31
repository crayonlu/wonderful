package app

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/reducer"
	"github.com/crayonlu/wonderful/tui/textutil"
)

func isQueueToggleKey(k tea.KeyPressMsg) bool {
	s := k.String()
	ks := k.Keystroke()
	if s == "ctrl+;" || ks == "ctrl+;" || s == "ctrl+'" || ks == "ctrl+'" {
		return true
	}
	if k.Mod&tea.ModCtrl == 0 {
		return false
	}
	return k.Code == ';' || k.Code == '\''
}

func (m *Model) sessionPaneOpen() bool {
	return m.blockViewerOpen || m.queueOpen || m.todosOpen
}

func (m *Model) handleSessionPaneKey(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.blockViewerOpen {
		return m.handleBlockViewerKey(k)
	}
	if m.queueOpen {
		if k.String() == "esc" || isQueueToggleKey(k) {
			m.queueOpen = false
		}
		return m, nil
	}
	if m.todosOpen {
		if k.String() == "esc" || isCtrlKey(k, "t") {
			m.todosOpen = false
		}
		return m, nil
	}
	return m, nil
}

func (m *Model) toggleQueuePane(sid string) {
	queued := m.followUps[sid]
	if len(queued) == 0 {
		m.queueOpen = false
		m.setNotice("No queued follow-ups")
		return
	}
	m.queueOpen = !m.queueOpen
	if m.queueOpen {
		m.todosOpen = false
	}
}

func (m *Model) toggleTodosPane() {
	m.todosOpen = !m.todosOpen
	if m.todosOpen {
		m.queueOpen = false
	}
}

func (m *Model) renderQueueOverlay(width, height int) []string {
	sid := m.activeSessionID()
	items := m.followUps[sid]
	th := m.cfg.Theme
	inner := modalContentWidth(width)
	body := []string{paint(th, "accent", true, "Follow-up queue"), ""}
	_, vPad := modalPadding(width, height)
	maxRows := maxInt(height-10-2*vPad, 1)
	if len(items) == 0 {
		body = append(body, paint(th, "muted", false, "No queued follow-ups"))
	}
	for i, item := range items {
		if i >= maxRows {
			body = append(body, paint(th, "muted", false, fmt.Sprintf("+%d more", len(items)-i)))
			break
		}
		body = append(body, textutil.Truncate(fmt.Sprintf("%d. %s", i+1, oneLineText(item)), inner))
	}
	if height >= 16 {
		body = append(body, "")
	}
	body = append(body, paint(th, "muted", false, "Esc close"))
	return frameModal(th, "Follow-up queue", "accent", body, width, height, m.composerTop)
}

func (m *Model) planPaneLines(sid string) []string {
	sm := m.state.Sessions[sid]
	if sm == nil {
		return []string{"No plan items yet"}
	}
	var lines []string
	for _, e := range sm.Entries {
		if e.Kind != reducer.EntryPlan || strings.TrimSpace(e.Text) == "" {
			continue
		}
		lines = append(lines, strings.Split(e.Text, "\n")...)
	}
	if len(lines) == 0 {
		return []string{"No plan items yet"}
	}
	return lines
}

func (m *Model) renderTodosOverlay(width, height int) []string {
	th := m.cfg.Theme
	inner := modalContentWidth(width)
	body := []string{paint(th, "accent", true, "Todos"), ""}
	_, vPad := modalPadding(width, height)
	maxRows := maxInt(height-10-2*vPad, 1)
	for i, line := range m.planPaneLines(m.activeSessionID()) {
		if i >= maxRows {
			break
		}
		body = append(body, stylePlanLine(th, textutil.Truncate(line, inner)))
	}
	if height >= 16 {
		body = append(body, "")
	}
	body = append(body, paint(th, "muted", false, "Esc close"))
	return frameModal(th, "Todos", "accent", body, width, height, m.composerTop)
}

func (m *Model) closeSessionPanes() {
	m.closeBlockViewer()
	m.queueOpen = false
	m.todosOpen = false
	m.exitShellMode()
}
