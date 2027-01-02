package app

import (
	"context"
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/statusline"
)

type statusLineResultMsg struct {
	lines   []string
	trigger string
	err     error
}

type statusLineTickMsg struct{}

const statusLineDebounce = 300 * time.Millisecond

func (m *Model) statusLineEnabled() bool {
	return m.statusLineType == "command" && m.statusLineCommand != ""
}

// statusLineTimerCmd keeps a single periodic refresh timer armed when
// [ui.status_line] refresh_interval is configured for a command row.
func (m *Model) statusLineTimerCmd() tea.Cmd {
	if !m.statusLineEnabled() || m.statusLineRefreshSec < 1 || m.statusLineTimerArmed || m.headless {
		return nil
	}
	m.statusLineTimerArmed = true
	interval := time.Duration(m.statusLineRefreshSec) * time.Second
	return tea.Tick(interval, func(time.Time) tea.Msg { return statusLineTickMsg{} })
}

func (m *Model) statusLineTriggerSig() string {
	st := m.statusState()
	sid := m.activeSessionID()
	act := ""
	if row, ok := m.state.Roster[sid]; ok {
		act = row.Activity
	}
	return fmt.Sprintf("%s|%s|%s|%s|%d|%s|%s", sid, st.Model, st.SessionName, st.GitBranch, st.ContextPercent, act, m.statusLineCommand)
}

// maybeRunStatusLine starts an async status script run when session state
// changed (debounced so fast streaming frames never spawn overlapping scripts).
func (m *Model) maybeRunStatusLine() tea.Cmd {
	if !m.statusLineEnabled() || m.statusLineRunning || m.headless {
		return nil
	}
	now := m.now()
	sig := m.statusLineTriggerSig()
	if m.statusLineLastSig != sig {
		if !m.statusLineLastRun.IsZero() {
			since := now.Sub(m.statusLineLastRun)
			if since < statusLineDebounce {
				if !m.statusLineDebounceArmed {
					m.statusLineDebounceArmed = true
					wait := statusLineDebounce - since
					return tea.Tick(wait, func(time.Time) tea.Msg { return statusLineTickMsg{} })
				}
				return nil
			}
		}
		return m.startStatusLineCmd("state")
	}
	if m.statusLineRefreshSec > 0 && !m.statusLineLastRun.IsZero() &&
		now.Sub(m.statusLineLastRun) >= time.Duration(m.statusLineRefreshSec)*time.Second {
		return m.startStatusLineCmd("refresh_interval")
	}
	return nil
}

// RefreshStatusLineNow forces an immediate external status line run.
func (m *Model) RefreshStatusLineNow() tea.Cmd {
	if !m.statusLineEnabled() || m.statusLineRunning {
		return nil
	}
	return m.startStatusLineCmd("state")
}

func (m *Model) startStatusLineCmd(trigger string) tea.Cmd {
	st := m.statusState()
	sid := m.activeSessionID()
	payload := statusline.Payload{
		SchemaVersion: 1,
		Version:       "wf-tui",
		SessionID:     sid,
		SessionName:   st.SessionName,
		CWD:           st.CWD,
		Model:         statusline.ModelInfo{ID: st.Model, DisplayName: st.Model},
		Workspace:     statusline.WorkspaceInfo{CurrentDir: st.CWD, Branch: st.GitBranch},
		Trigger:       trigger,
	}
	if st.ContextPercent > 0 {
		pct := st.ContextPercent
		rem := 100 - pct
		payload.ContextWindow.UsedPercentage = &pct
		payload.ContextWindow.RemainingPercentage = &rem
	}
	if m.isWorking(sid) {
		if started, ok := m.turnStart[sid]; ok {
			ms := started.UnixMilli()
			payload.Turn = &statusline.TurnInfo{StartedAtMS: &ms}
		}
	}
	cols := max(m.size.Width-2*m.layoutPad(m.size.Width)-2*m.statusLinePadding, 1)
	rows := max(len(m.statusLineLines), 1)
	dir, script, pad := st.CWD, m.statusLineCommand, m.statusLinePadding
	sig := m.statusLineTriggerSig()
	m.statusLineRunning = true
	m.statusLineLastRun = m.now()
	m.statusLineLastSig = sig
	return func() tea.Msg {
		lines, err := statusline.Run(context.Background(), dir, script, payload, cols, rows, pad)
		return statusLineResultMsg{lines: lines, err: err, trigger: trigger}
	}
}

func (m *Model) applyStatusLineResult(v statusLineResultMsg) {
	m.statusLineRunning = false
	if v.err != nil {
		// Refresh runs keep the last good output rather than flashing errors.
		if v.trigger != "refresh_interval" || len(m.statusLineLines) == 0 {
			m.statusLineLines = []string{"[status line: exit error]"}
		}
		return
	}
	m.statusLineLines = v.lines
}
