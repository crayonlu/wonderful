package app

import (
	"encoding/json"
	"fmt"
	"os"

	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/reducer"
)

// syncSession attaches the client to one non-child session on demand.
// ACP forbids session/load on child sessions (0830); before replaying, drop
// cached transcript entries so --resume and rewind reloads stay deduplicated
// (0858).
func (m *Model) syncSession(sid string) tea.Cmd {
	if sid == "" {
		return nil
	}
	if sm := m.state.Sessions[sid]; sm != nil && sm.IsChild {
		return nil
	}
	m.reduce(reducer.ClearSessionEntriesMsg{SessionID: sid})
	return m.callCmd("session/load", map[string]any{"sessionId": sid})
}

func (m *Model) newSession() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := callCtx()
		defer cancel()
		wd := m.cfg.Cwd
		if wd == "" {
			var wdErr error
			wd, wdErr = os.Getwd()
			if wdErr != nil {
				wd = "/tmp"
			}
		}
		var res struct {
			SessionID string `json:"sessionId"`
		}
		err := m.tr.Call(ctx, "session/new", map[string]any{"cwd": wd}, &res)
		if err == nil && res.SessionID != "" {
			return sessionCreatedMsg{sessionID: res.SessionID}
		}
		return actionDoneMsg{method: "session/new", err: err}
	}
}

// callCmd issues one JSON-RPC request and reports completion via actionDoneMsg.
func (m *Model) callCmd(method string, params any) tea.Cmd {
	sid := ""
	if mp, ok := params.(map[string]any); ok {
		if s, ok := mp["sessionId"].(string); ok {
			sid = s
		}
	}
	return func() tea.Msg {
		ctx, cancel := callCtx()
		defer cancel()
		err := m.tr.Call(ctx, method, params, nil)
		return actionDoneMsg{method: method, sessionID: sid, err: err}
	}
}

// opCall routes a typed control op through _com.wonderful/op/call (0829/0837).
// Unlike background discovery, every user-invoked op returns a typed result so
// the TUI can render visible feedback inside the session transcript.
func (m *Model) opCall(sid, op string, args json.RawMessage) tea.Cmd {
	var chooser *pickerModal
	if op == "model.list" {
		chooser = m.modelChooser()
	}
	params := map[string]any{"op": op}
	if len(args) == 0 {
		params["args"] = json.RawMessage(`{}`)
	} else {
		params["args"] = args
	}
	if sid != "" {
		params["sessionId"] = sid
	}
	return func() tea.Msg {
		ctx, cancel := callCtx()
		defer cancel()
		var out struct {
			OK     bool            `json:"ok"`
			Result json.RawMessage `json:"result"`
		}
		err := m.tr.Call(ctx, "_com.wonderful/op/call", params, &out)
		if err == nil && !out.OK {
			err = fmt.Errorf("WF0837: op %s returned ok=false", op)
		}
		return opResultMsg{sessionID: sid, op: op, args: args, result: out.Result, err: err, chooser: chooser}
	}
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
	return func() tea.Msg {
		ctx, cancel := callCtx()
		defer cancel()
		err := m.tr.Call(ctx, "session/delete", map[string]any{"sessionId": sid, "confirm": true}, nil)
		return actionDoneMsg{method: "session/delete", sessionID: sid, err: err}
	}
}

// forkSession copies the current session through _com.wonderful/session/fork
// and switches to the new id the same way session/new does (0875).
func (m *Model) forkSession(sid string) tea.Cmd {
	if sid == "" {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := callCtx()
		defer cancel()
		var res struct {
			SessionID string `json:"sessionId"`
		}
		err := m.tr.Call(ctx, "_com.wonderful/session/fork", map[string]any{"sessionId": sid}, &res)
		if err == nil && res.SessionID != "" {
			return sessionCreatedMsg{sessionID: res.SessionID}
		}
		if err == nil {
			err = fmt.Errorf("WF0875: session/fork returned no sessionId")
		}
		return actionDoneMsg{method: "_com.wonderful/session/fork", err: err}
	}
}

func (m *Model) togglePin(sid string, pinned bool) tea.Cmd {
	if sid == "" {
		return nil
	}
	return m.callCmd("_com.wonderful/workspace/pin", map[string]any{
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
	m.closeSessionPanes()
}
