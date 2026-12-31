package app

import (
	"errors"

	tea "charm.land/bubbletea/v2"
)

const deleteConfirmNotice = "Type /delete again to confirm"

// confirmDeleteSession requires a second /delete before calling session/delete
// (0875). Busy sessions reuse the server refusal and never become a prompt.
func (m *Model) confirmDeleteSession(sid string) tea.Cmd {
	if sid == "" {
		return nil
	}
	if m.sessionDeleteBusy(sid) {
		m.deleteSlashArmedSID = ""
		m.pushError(errors.New("cannot delete a working or needs_input session"))
		return nil
	}
	if m.deleteSlashArmedSID == sid {
		m.deleteSlashArmedSID = ""
		m.setNotice("")
		return m.deleteSession(sid)
	}
	m.deleteSlashArmedSID = sid
	m.setNotice(deleteConfirmNotice)
	return nil
}

func (m *Model) sessionDeleteBusy(sid string) bool {
	row, ok := m.state.Roster[sid]
	return ok && (row.Activity == "working" || row.Activity == "needs_input")
}

func (m *Model) disarmDeleteSlash() {
	m.deleteSlashArmedSID = ""
}
