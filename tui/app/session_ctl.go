package app

import (
	"encoding/json"
	"os"

	tea "charm.land/bubbletea/v2"
)

// syncSession attaches the client to one non-child session on demand.
// ACP forbids session/load on child sessions (0830).
func (m *Model) syncSession(sid string) tea.Cmd {
	if sid == "" {
		return nil
	}
	if sm := m.state.Sessions[sid]; sm != nil && sm.IsChild {
		return nil
	}
	return m.callCmd("session/load", map[string]any{"sessionId": sid})
}

func (m *Model) newSession() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := callCtx()
		defer cancel()
		wd, err := os.Getwd()
		if err != nil {
			wd = "/tmp"
		}
		var res struct {
			SessionID string `json:"sessionId"`
		}
		err = m.tr.Call(ctx, "session/new", map[string]any{"cwd": wd}, &res)
		if err == nil && res.SessionID != "" {
			return sessionCreatedMsg{sessionID: res.SessionID}
		}
		return actionDoneMsg{method: "session/new", err: err}
	}
}

// callCmd issues one JSON-RPC request and reports completion via actionDoneMsg.
func (m *Model) callCmd(method string, params any) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := callCtx()
		defer cancel()
		err := m.tr.Call(ctx, method, params, nil)
		return actionDoneMsg{method: method, err: err}
	}
}

// opCall routes a typed control op through _com.wonderful/op/call (0829).
// Slash strings are never sent as a prompt to the model.
func (m *Model) opCall(sid, op string, args json.RawMessage) tea.Cmd {
	params := map[string]any{"op": op}
	if len(args) == 0 {
		params["args"] = json.RawMessage(`{}`)
	} else {
		params["args"] = args
	}
	if sid != "" {
		params["sessionId"] = sid
	}
	return m.callCmd("_com.wonderful/op/call", params)
}

func (m *Model) cancelSession(sid string) tea.Cmd {
	if sid == "" {
		return nil
	}
	return m.callCmd("session/cancel", map[string]any{"sessionId": sid})
}

func (m *Model) deleteSession(sid string) tea.Cmd {
	if sid == "" {
		return nil
	}
	return m.callCmd("session/delete", map[string]any{"sessionId": sid, "confirm": true})
}

func (m *Model) togglePin(sid string, pinned bool) tea.Cmd {
	if sid == "" {
		return nil
	}
	return m.callCmd("_com.wonderful/dashboard/pin", map[string]any{
		"sessionId": sid, "pinned": pinned,
	})
}

// syncSessionState aligns local focus/view state with an active session switch.
func (m *Model) syncSessionState(sid string) {
	sm := m.state.Sessions[sid]
	m.promptFocused = sm != nil && !sm.IsChild
	m.scrollTop = 0
	m.followTail = true
	m.subagentSelected = -1
	m.closePalette()
}
