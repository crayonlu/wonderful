package app

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/reducer"
)

// resumeSession is one row from session/list (0851).
type resumeSession struct {
	SessionID       string `json:"sessionId"`
	Title           string `json:"title"`
	Cwd             string `json:"cwd"`
	IsSubagent      bool   `json:"isSubagent"`
	IsChild         bool   `json:"isChild"`
	ParentSessionID string `json:"parentSessionId"`
}

// openResumePicker asks the server for session/list and shows the fuzzy resume
// picker when the result arrives (0851). No transcript is read from disk.
func (m *Model) openResumePicker() tea.Cmd {
	m.picker = &pickerModal{
		Kind: pickerKindResume, Title: "Resume session",
		Current: m.activeSessionID(), SessionID: m.activeSessionID(),
	}
	m.closePalette()
	return func() tea.Msg {
		ctx, cancel := callCtx()
		defer cancel()
		var out struct {
			Sessions []resumeSession `json:"sessions"`
		}
		err := m.tr.Call(ctx, "session/list", nil, &out)
		if err != nil {
			return resumeListMsg{err: err}
		}
		return resumeListMsg{sessions: out.Sessions}
	}
}

// isResumeChild filters subagent / child sessions out of the resume list.
func isResumeChild(s resumeSession, st *reducer.UiState) bool {
	if s.IsSubagent || s.IsChild || s.ParentSessionID != "" {
		return true
	}
	if st == nil {
		return false
	}
	if row, ok := st.Roster[s.SessionID]; ok && (row.IsSubagent || row.ParentSessionID != "") {
		return true
	}
	if sm := st.Sessions[s.SessionID]; sm != nil && (sm.IsChild || sm.ParentSessionID != "") {
		return true
	}
	return false
}

// resumePickerItems converts session/list rows into picker options, dropping
// child sessions and showing the title (or the first 8 runes of the session id).
func resumePickerItems(sessions []resumeSession, st *reducer.UiState) []pickerItem {
	out := make([]pickerItem, 0, len(sessions))
	for _, s := range sessions {
		if s.SessionID == "" || isResumeChild(s, st) {
			continue
		}
		short := s.SessionID
		if r := []rune(short); len(r) > 8 {
			short = string(r[:8])
		}
		label, desc := short, ""
		if strings.TrimSpace(s.Title) != "" {
			label, desc = strings.TrimSpace(s.Title), short
		}
		out = append(out, pickerItem{ID: s.SessionID, Label: label, Description: desc})
	}
	return out
}

// loadResumeSession switches to sid and requests session/load (0851).
// Cached entries are cleared before replay so a resumed session never shows
// its live turns twice (0858).
func (m *Model) loadResumeSession(sid string) tea.Cmd {
	sid = strings.TrimSpace(sid)
	if sid == "" {
		return m.openResumePicker()
	}
	m.tr.TrackSession(sid)
	m.selectSession(sid)
	m.syncSessionState(sid)
	m.reduce(reducer.ClearSessionEntriesMsg{SessionID: sid})
	return m.callCmd("session/load", map[string]any{"sessionId": sid})
}
