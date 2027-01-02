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
	Archived        bool   `json:"archived"`
}

// openResumePicker asks the server for session/list and shows the fuzzy resume
// picker when the result arrives (0851). No transcript is read from disk.
func (m *Model) openResumePicker() tea.Cmd {
	m.picker = &pickerModal{
		Kind: pickerKindResume, Title: "Resume session",
		Current: m.activeSessionID(), SessionID: m.activeSessionID(),
		SearchMode: false,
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
		if s.Archived {
			if desc != "" {
				desc += " · archived"
			} else {
				desc = "archived"
			}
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
	m.setLocalArchived(sid, false)
	m.syncSessionState(sid)
	m.reduce(reducer.ClearSessionEntriesMsg{SessionID: sid})
	return m.callCmd("session/load", map[string]any{"sessionId": sid})
}

// handleResumePickerKey follows Grok Build's /resume picker contract (observed in
// Grok 2.0.31): default focus is on the session list (`/ to search`), `/` enters
// text search, and `d` then `y` permanently deletes the selected session.
func (m *Model) handleResumePickerKey(p *pickerModal, k tea.KeyPressMsg) tea.Cmd {
	s := k.String()
	// Delete confirmation sub-state: y confirms, anything else cancels.
	if p.DeleteArmedID != "" {
		id := p.DeleteArmedID
		p.DeleteArmedID = ""
		if s == "y" || s == "Y" {
			m.setLocalRowDeleted(id)
			for i, it := range p.Items {
				if it.ID == id {
					p.Items = append(p.Items[:i], p.Items[i+1:]...)
					break
				}
			}
			if p.Selected >= len(p.filtered()) {
				p.Selected = maxInt(len(p.filtered())-1, 0)
			}
			m.setNotice("Deleted session " + id)
			return m.deleteSession(id)
		}
		return nil
	}

	items := p.filtered()
	if p.SearchMode {
		switch s {
		case "esc":
			p.SearchMode = false
			p.Filter = ""
			p.Selected = 0
			return nil
		case "enter":
			if p.Loading || len(items) == 0 {
				return nil
			}
			return m.pickerSubmit(p, items[clampInt(p.Selected, 0, len(items)-1)])
		case "up":
			if len(items) > 0 {
				p.Selected = (p.Selected - 1 + len(items)) % len(items)
			}
			return nil
		case "down":
			if len(items) > 0 {
				p.Selected = (p.Selected + 1) % len(items)
			}
			return nil
		case "backspace":
			r := []rune(p.Filter)
			if len(r) > 0 {
				p.Filter = string(r[:len(r)-1])
			}
			p.Selected = 0
			return nil
		default:
			if text := printable(k); text != "" {
				p.Filter += text
				p.Selected = 0
			}
			return nil
		}
	}

	// List-focused default state (Grok).
	switch s {
	case "esc":
		if p.Filter != "" {
			p.Filter = ""
			p.Selected = 0
			return nil
		}
		m.picker = nil
		return nil
	case "enter":
		if p.Loading || len(items) == 0 {
			return nil
		}
		return m.pickerSubmit(p, items[clampInt(p.Selected, 0, len(items)-1)])
	case "up":
		if len(items) > 0 {
			p.Selected = (p.Selected - 1 + len(items)) % len(items)
		}
		return nil
	case "down", "tab":
		if len(items) > 0 {
			p.Selected = (p.Selected + 1) % len(items)
		}
		return nil
	case "shift+tab":
		if len(items) > 0 {
			p.Selected = (p.Selected - 1 + len(items)) % len(items)
		}
		return nil
	case "/":
		p.SearchMode = true
		return nil
	case "d":
		if !p.Loading && len(items) > 0 {
			sel := items[clampInt(p.Selected, 0, len(items)-1)]
			p.DeleteArmedID = sel.ID
		}
		return nil
	}
	if isCtrlSlash(k) {
		p.SearchMode = true
		return nil
	}
	return nil
}

func (m *Model) setLocalRowDeleted(id string) {
	next := *m.state
	next.Roster = make(map[string]reducer.RosterRow, len(m.state.Roster))
	for k, row := range m.state.Roster {
		if k != id {
			next.Roster[k] = row
		}
	}
	m.state = &next
}
