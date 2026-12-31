package app

import (
	"encoding/json"

	tea "charm.land/bubbletea/v2"
)

func isShiftTab(k tea.KeyPressMsg) bool {
	if k.Mod&tea.ModShift == 0 {
		return false
	}
	s := k.String()
	ks := k.Keystroke()
	return s == "shift+tab" || ks == "shift+tab" || k.Code == tea.KeyTab
}

func (m *Model) planEnterAvailable() bool {
	if m.availableOps == nil {
		return true
	}
	return m.availableOps["plan.enter"]
}

// togglePlanMode cycles Normal → Plan on Shift+Tab without sending a prompt (0882).
func (m *Model) togglePlanMode(sid string) tea.Cmd {
	if m.planMode {
		m.planMode = false
		m.setNotice("Normal mode")
		return nil
	}
	if !m.planEnterAvailable() {
		m.setNotice("plan.enter unavailable")
		return nil
	}
	m.planMode = true
	m.setNotice("Plan")
	args, _ := json.Marshal(map[string]string{"goal": "continue"})
	return m.opCall(sid, "plan.enter", args)
}
