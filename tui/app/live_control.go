package app

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/reducer"
	"github.com/crayonlu/wonderful/tui/textutil"
)

// placeholderWorking replaces the focused composer hint while a live turn runs.
const placeholderWorking = "Type to steer live turn… (Enter steer · Ctrl+J follow-up · Ctrl+X interrupt)"

// followUpQueueMaxLines is the number of queued previews shown above the composer.
const followUpQueueMaxLines = 3

// uiKindFollowUp is the local UI action for the /followup <text> fallback.
const uiKindFollowUp = "follow_up"

// isChildSession reports whether sid is a read-only child subagent session.
func (m *Model) isChildSession(sid string) bool {
	if sm := m.state.Sessions[sid]; sm != nil && sm.IsChild {
		return true
	}
	if row, ok := m.state.Roster[sid]; ok {
		return row.IsSubagent || row.ParentSessionID != ""
	}
	return false
}

// isWorking reports whether sid is an active parent session running a turn.
func (m *Model) isWorking(sid string) bool {
	if sid == "" || m.isChildSession(sid) {
		return false
	}
	row, ok := m.state.Roster[sid]
	return ok && row.Activity == "working"
}

// steerSession injects text into the in-flight turn without starting a new prompt.
func (m *Model) steerSession(sid, text string) tea.Cmd {
	return m.callCmd("_com.wonderful/session/steer", map[string]any{
		"sessionId": sid, "text": text,
	})
}

// followUpSession queues text to run automatically after the current turn ends.
func (m *Model) followUpSession(sid, text string) tea.Cmd {
	return m.callCmd("_com.wonderful/session/follow_up", map[string]any{
		"sessionId": sid, "text": text,
	})
}

// queueFollowUp records a preview badge and forwards the follow-up to the server.
func (m *Model) queueFollowUp(sid, text string) tea.Cmd {
	text = strings.TrimSpace(text)
	if sid == "" || text == "" || m.isChildSession(sid) {
		return nil
	}
	if m.followUps == nil {
		m.followUps = map[string][]string{}
	}
	m.followUps[sid] = append(m.followUps[sid], text)
	return m.followUpSession(sid, text)
}

// followUpBadge renders the queued follow-up preview above the composer.
func (m *Model) followUpBadge(sid string) string {
	queued := m.followUps[sid]
	if len(queued) == 0 {
		return ""
	}
	preview := oneLineText(queued[len(queued)-1])
	const maxPreview = 60
	if r := []rune(preview); len(r) > maxPreview {
		preview = string(r[:maxPreview]) + "…"
	}
	return fmt.Sprintf("↳ queued follow-up (%d): %s", len(queued), preview)
}

// followUpQueueLines renders up to three numbered follow-up previews above the
// composer, with a "+N more" summary when the queue is deeper (0852).
func followUpQueueLines(items []string, width int) []string {
	if len(items) == 0 || width < 3 {
		return nil
	}
	const maxPreview = 60
	n := minInt(len(items), followUpQueueMaxLines)
	out := make([]string, 0, n+1)
	for i := range n {
		preview := oneLineText(items[i])
		if r := []rune(preview); len(r) > maxPreview {
			preview = string(r[:maxPreview]) + "…"
		}
		out = append(out, textutil.Truncate(fmt.Sprintf("↳ %d. %s", i+1, preview), width))
	}
	if extra := len(items) - n; extra > 0 {
		out = append(out, textutil.Truncate(fmt.Sprintf("↳ +%d more", extra), width))
	}
	return out
}

// submitLiveSteer routes a non-slash Enter press during a working turn to steer.
func (m *Model) submitLiveSteer(sid, text string) tea.Cmd {
	text = strings.TrimSpace(text)
	if sid == "" || text == "" || !m.isWorking(sid) {
		return nil
	}
	m.consumeDraft(sid)
	m.restoreStash(sid)
	m.reduce(reducer.AppendEntryMsg{
		SessionID: sid, Kind: reducer.EntryNotice, Text: "steer: " + text,
	})
	return m.steerSession(sid, text)
}

// interruptWorkingTurn cancels the active parent turn and shows an immediate
// acknowledgement. Child subagent cancellation stays in handleChildDetailKey.
func (m *Model) interruptWorkingTurn(sid string) tea.Cmd {
	if !m.isWorking(sid) {
		return nil
	}
	m.setNotice("Interrupting turn…")
	return m.cancelSession(sid)
}

// isCtrlKey reports whether k is the named Ctrl+<key> chord.
func isCtrlKey(k tea.KeyPressMsg, name string) bool {
	if k.Mod&tea.ModCtrl == 0 {
		return false
	}
	want := "ctrl+" + name
	return k.String() == want || k.Keystroke() == want
}
