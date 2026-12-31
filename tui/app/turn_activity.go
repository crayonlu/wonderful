package app

import "time"

func (m *Model) pushError(err error) {
	if err == nil {
		return
	}
	s := err.Error()
	if s == "" {
		return
	}
	m.errorSeq++
	m.errors = append(m.errors, s)
	if len(m.errors) > 3 {
		m.errors = m.errors[len(m.errors)-3:]
	}
}

// clearErrors removes stale failure ribbons from the error banner (0860).
func (m *Model) clearErrors() {
	m.errors = nil
}

func (m *Model) setNotice(s string) {
	m.notice = oneLineText(s)
}

// snapshotTurnErrors records errorSeq at prompt submit so a later working
// roster update cannot hide a failure that already arrived (issue 0872).
func (m *Model) snapshotTurnErrors(sid string) {
	if sid == "" {
		return
	}
	if m.turnErrorSeq == nil {
		m.turnErrorSeq = map[string]uint64{}
	}
	m.turnErrorSeq[sid] = m.errorSeq
}

func (m *Model) syncTurnTimers() {
	now := m.now()
	if m.lastActivity == nil {
		m.lastActivity = map[string]string{}
	}
	if m.turnErrorSeq == nil {
		m.turnErrorSeq = map[string]uint64{}
	}
	for sid, row := range m.state.Roster {
		prev := m.lastActivity[sid]
		m.lastActivity[sid] = row.Activity
		if row.Activity == "working" {
			if _, ok := m.turnStart[sid]; !ok {
				m.turnStart[sid] = now
				// 0872: keep the snapshot taken at prompt submit so a failure
				// that arrives before the working roster cannot be cleared.
				if _, snapped := m.turnErrorSeq[sid]; !snapped {
					m.turnErrorSeq[sid] = m.errorSeq
				}
			}
			continue
		}
		delete(m.turnStart, sid)
		// 0836: queued follow-up badges belong to the active turn only.
		delete(m.followUps, sid)
		// 0860: a successful turn returning the session to idle clears the
		// previous failure ribbon, provided no new error arrived during it.
		if (row.Activity == "idle" || row.Activity == "completed") &&
			(prev == "working" || prev == "failed") &&
			m.turnErrorSeq[sid] == m.errorSeq {
			m.clearErrors()
		}
		delete(m.turnErrorSeq, sid)
	}
	for sid := range m.turnStart {
		if _, ok := m.state.Roster[sid]; !ok {
			delete(m.turnStart, sid)
		}
	}
	for sid := range m.followUps {
		if row, ok := m.state.Roster[sid]; !ok || row.Activity != "working" {
			delete(m.followUps, sid)
		}
	}
	for sid := range m.lastActivity {
		if _, ok := m.state.Roster[sid]; !ok {
			delete(m.lastActivity, sid)
			delete(m.turnErrorSeq, sid)
		}
	}
}

func (m *Model) turnSeconds(sid string) int64 {
	start, ok := m.turnStart[sid]
	if !ok {
		return 0
	}
	d := m.now().Sub(start)
	if d < 0 {
		return 0
	}
	return int64(d / time.Second)
}
