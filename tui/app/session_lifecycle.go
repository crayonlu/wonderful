package app

import (
	"errors"

	tea "charm.land/bubbletea/v2"
)

const deleteConfirmNotice = "Type /delete again to confirm"

func (m *Model) sessionTitleOrID(sid string) string {
	row, ok := m.state.Roster[sid]
	if !ok || row.Title == "" {
		return sid
	}
	return row.Title
}

// deleteBannerText returns the persistent confirmation/refusal banner for a
// pending deletion, or "" when none is active. Unlike m.notice (cleared on every
// keystroke), this stays visible while the user types a second /delete.
func (m *Model) deleteBannerText() string {
	if m.deleteArmedID != "" {
		return `Press Delete again to delete "` + m.sessionTitleOrID(m.deleteArmedID) + `" · Esc to cancel (Mac: fn+Delete)`
	}
	if m.deleteSlashArmedSID != "" {
		return `Type /delete again to delete "` + m.sessionTitleOrID(m.deleteSlashArmedSID) + `" (permanent) · Esc to cancel`
	}
	return m.dashDeleteMsg
}

// confirmDeleteSession requires a second /delete within 8s before calling
// session/delete (0875). Expiry runs through the shared spinner tick loop (kept
// alive by hasActiveWork while armed), avoiding one-off timer commands that
// synchronous test drivers would have to sleep on.
func (m *Model) confirmDeleteSession(sid string) tea.Cmd {
	if sid == "" {
		return nil
	}
	now := m.now().UnixMilli()
	if m.sessionDeleteBusy(sid) {
		m.disarmDeleteAll()
		m.pushError(errors.New("cannot delete a working or needs_input session — press Ctrl+X to stop it first"))
		return nil
	}
	if m.deleteSlashArmedSID == sid && m.deleteSlashArmedUntil > now {
		m.disarmDeleteAll()
		m.setNotice("")
		return m.deleteSession(sid)
	}
	m.deleteArmedID = ""
	m.deleteArmedUntil = 0
	m.dashDeleteMsg = ""
	m.deleteSlashArmedSID = sid
	m.deleteSlashArmedUntil = now + 8000
	m.setNotice(deleteConfirmNotice)
	return nil
}

func (m *Model) sessionDeleteBusy(sid string) bool {
	row, ok := m.state.Roster[sid]
	return ok && (row.Activity == "working" || row.Activity == "needs_input")
}

func (m *Model) disarmDeleteSlash() {
	m.deleteSlashArmedSID = ""
	m.deleteSlashArmedUntil = 0
}

func (m *Model) disarmDeleteAll() {
	m.deleteArmedID = ""
	m.deleteArmedUntil = 0
	m.disarmDeleteSlash()
	m.dashDeleteMsg = ""
	m.dashDeleteMsgUntil = 0
}
