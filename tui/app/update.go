package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/client"
	"github.com/crayonlu/wonderful/tui/keymap"
	"github.com/crayonlu/wonderful/tui/reducer"
	"github.com/crayonlu/wonderful/tui/rewind"
	"github.com/crayonlu/wonderful/tui/view"
)

const (
	minWidth  = 20
	maxWidth  = 400
	minHeight = 4
	maxHeight = 200
)

// statusMsg carries one transport status transition.
type statusMsg struct{ ev client.StatusEvent }

// inboundMsg carries one server notification or reverse request.
type inboundMsg struct{ msg client.Inbound }

// syncDoneMsg carries the result of session/list + roster/subscribe + op/skill
// catalogue discovery.
type syncDoneMsg struct {
	gen      uint64
	sessions []string
	entries  []reducer.RosterRow
	ops      map[string]bool
	skills   []skillSpec
	err      error
}

// promptResultMsg carries a completed session/prompt call.
type promptResultMsg struct {
	sessionID string
	err       error
}

// actionDoneMsg carries the result of a protocol call.
type actionDoneMsg struct {
	method string
	err    error
}

// sessionCreatedMsg selects a freshly created session.
type sessionCreatedMsg struct{ sessionID string }

// rewindListMsg carries the loaded rewind checkpoints.
type rewindListMsg struct {
	sessionID string
	points    []rewind.RewindPointView
	canUndo   bool
	err       error
}

// rewindPreviewMsg carries the read-only preview of a checkpoint.
type rewindPreviewMsg struct {
	files []string
	err   error
}

// rewindResultMsg carries the result of rewind/to or rewind/undo.
type rewindResultMsg struct {
	result rewind.RewindResultView
	err    error
}

// tickMsg advances the demand-driven working spinner and turn timer.
type tickMsg struct{}

const tickInterval = 200 * time.Millisecond

// hasActiveWork reports whether the UI needs a live 200ms tick.
func (m *Model) hasActiveWork() bool {
	if m.deleteArmedID != "" {
		return true
	}
	for _, row := range m.state.Roster {
		if row.Activity == "working" {
			return true
		}
	}
	return false
}

// spinnerTickCmd schedules at most one pending 200ms tick, and only while
// there is active work or an armed delete confirmation.
func (m *Model) spinnerTickCmd() tea.Cmd {
	if m.headless || m.tickRunning || !m.hasActiveWork() {
		return nil
	}
	m.tickRunning = true
	return tea.Tick(tickInterval, func(time.Time) tea.Msg { return tickMsg{} })
}

// Update implements tea.Model.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch v := msg.(type) {
	case tea.WindowSizeMsg:
		m.size = view.Size{
			Width:  clampInt(v.Width, minWidth, maxWidth),
			Height: clampInt(v.Height, minHeight, maxHeight),
		}
		return m, nil
	case statusMsg:
		return m, tea.Batch(m.ApplyStatus(v.ev), m.waitStatus())
	case inboundMsg:
		return m, tea.Batch(m.ApplyInbound(v.msg), m.waitInbound())
	case syncDoneMsg:
		if v.err != nil {
			m.pushError(v.err)
		}
		if v.ops != nil {
			m.availableOps = v.ops
		}
		if len(v.skills) > 0 {
			m.skills = v.skills
		}
		if len(v.entries) > 0 || len(v.sessions) > 0 {
			m.reduce(reducer.RosterChangedMsg{Upserts: v.entries})
			for _, sid := range v.sessions {
				m.tr.TrackSession(sid)
			}
		}
		if v.err == nil {
			m.synced = true
		}
		m.syncTurnTimers()
		return m, nil
	case sessionCreatedMsg:
		m.tr.TrackSession(v.sessionID)
		m.reduce(reducer.SelectSessionMsg{SessionID: v.sessionID})
		m.syncSessionState(v.sessionID)
		return m, m.syncSession(v.sessionID)
	case promptResultMsg:
		if v.err != nil {
			m.pushError(v.err)
		}
		return m, nil
	case actionDoneMsg:
		if v.err != nil {
			m.pushError(v.err)
		}
		return m, nil
	case rewindListMsg:
		return m, m.handleRewindList(v)
	case rewindPreviewMsg:
		if m.rewind != nil {
			if v.err != nil {
				m.pushError(v.err)
				m.rewind.Hint = v.err.Error()
			} else if len(v.files) > 0 {
				m.rewind.Hint = fmt.Sprintf("%d affected file(s)", len(v.files))
			}
		}
		return m, nil
	case rewindResultMsg:
		if v.err != nil {
			m.pushError(v.err)
			if m.rewind != nil {
				m.rewind.Hint = v.err.Error()
			}
			return m, nil
		}
		if m.rewind != nil {
			m.rewind.ShowResult(v.result)
		}
		return m, nil
	case tickMsg:
		m.tickRunning = false
		m.spinnerFrame = (m.spinnerFrame + 1) % len(spinnerFrames)
		return m, m.spinnerTickCmd()
	case tea.KeyPressMsg:
		m.notice = ""
		_, cmd := m.handleKey(v)
		return m, tea.Batch(cmd, m.spinnerTickCmd())
	}
	return m, m.spinnerTickCmd()
}

// ApplyStatus applies one transport status transition and returns the sync
// command when the connection becomes ready (without the background status
// waiter, so callers can drive the loop deterministically).
func (m *Model) ApplyStatus(ev client.StatusEvent) tea.Cmd {
	if log := os.Getenv("WF_TUI_DEBUG_LOG"); log != "" {
		if f, err := os.OpenFile(log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
			_, _ = fmt.Fprintf(f, "status: %s gen=%d err=%v\n", ev.State, ev.Generation, ev.Err)
			_ = f.Close()
		}
	}
	m.reduce(reducer.ConnectionMsg{State: ev.State.String(), Generation: ev.Generation})
	m.syncTurnTimers()
	if ev.State == client.ConnReady {
		return m.syncOnReady(ev.Generation)
	}
	return nil
}

// ApplyInbound applies one server notification or reverse request and returns
// its follow-up commands (without the background inbound waiter).
func (m *Model) ApplyInbound(in client.Inbound) tea.Cmd {
	cmds := m.handleInbound(in)
	m.syncTurnTimers()
	return tea.Batch(cmds...)
}

// ApplyKey applies one key press and returns its protocol commands.
func (m *Model) ApplyKey(k tea.KeyPressMsg) tea.Cmd {
	m.notice = ""
	_, cmd := m.handleKey(k)
	return cmd
}

// RunCmd executes a command and applies its resulting messages back to Update,
// recursively draining batches. It never runs the background status/inbound
// waiters, so it is safe for deterministic headless driving.
func (m *Model) RunCmd(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	prev := m.headless
	m.headless = true
	defer func() { m.headless = prev }()
	msg := cmd()
	if msg == nil {
		return
	}
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, c := range batch {
			m.RunCmd(c)
		}
		return
	}
	_, next := m.Update(msg)
	if next != nil {
		m.RunCmd(next)
	}
}

// syncOnReady calls session/list, subscribes to roster/changed, discovers the
// server op/skill catalogues and (on the first connection) loads transcripts.
func (m *Model) syncOnReady(gen uint64) tea.Cmd {
	return func() tea.Msg {
		if m.tr == nil || m.tr.Generation() != gen {
			return nil
		}
		ctx, cancel := callCtx()
		defer cancel()
		var list struct {
			Sessions []struct {
				SessionID string `json:"sessionId"`
			} `json:"sessions"`
		}
		if err := m.tr.Call(ctx, "session/list", nil, &list); err != nil {
			return syncDoneMsg{gen: gen, err: err}
		}
		var roster struct {
			Entries []reducer.RosterRow `json:"entries"`
		}
		if err := m.tr.Call(ctx, "_com.wonderful/roster/subscribe", nil, &roster); err != nil {
			return syncDoneMsg{gen: gen, err: err}
		}
		ids := make([]string, 0, len(list.Sessions))
		for _, s := range list.Sessions {
			if s.SessionID != "" {
				ids = append(ids, s.SessionID)
			}
		}
		ops, skills := m.discoverCatalogues(ctx)
		if gen == 1 || !m.synced {
			for _, sid := range ids {
				m.tr.TrackSession(sid)
				_ = m.tr.Call(ctx, "session/load", map[string]any{"sessionId": sid}, nil)
			}
		}
		return syncDoneMsg{gen: gen, sessions: ids, entries: roster.Entries, ops: ops, skills: skills}
	}
}

func (m *Model) discoverCatalogues(ctx context.Context) (map[string]bool, []skillSpec) {
	var ops map[string]bool
	var out struct {
		OK     bool `json:"ok"`
		Result []struct {
			ID string `json:"id"`
		} `json:"result"`
	}
	if err := m.tr.Call(ctx, "_com.wonderful/op/call",
		map[string]any{"op": "op.list", "args": json.RawMessage(`{}`)}, &out); err == nil && out.OK {
		ops = make(map[string]bool, len(out.Result))
		for _, op := range out.Result {
			if op.ID != "" {
				ops[op.ID] = true
			}
		}
	}
	var skills []skillSpec
	if m.cfg.EnableSkillDiscovery {
		var sres struct {
			OK     bool            `json:"ok"`
			Result json.RawMessage `json:"result"`
		}
		if err := m.tr.Call(ctx, "_com.wonderful/op/call",
			map[string]any{"op": "skill.list", "args": json.RawMessage(`{}`)}, &sres); err == nil && sres.OK {
			skills = parseSkills(sres.Result)
		}
	}
	return ops, skills
}

func parseSkills(raw json.RawMessage) []skillSpec {
	var list []skillSpec
	if json.Unmarshal(raw, &list) == nil {
		return list
	}
	var wrapped struct {
		Skills []skillSpec `json:"skills"`
	}
	if json.Unmarshal(raw, &wrapped) == nil {
		return wrapped.Skills
	}
	return nil
}

// activeSessionID returns the session the prompt is currently bound to.
func (m *Model) activeSessionID() string {
	if m.state.ActiveSessionID != "" {
		return m.state.ActiveSessionID
	}
	rows := dashboardEntryRows(m.state)
	if m.selected >= 0 && m.selected < len(rows) {
		return rows[m.selected].SessionID
	}
	return ""
}

func (m *Model) draftOf(sid string) string {
	if d := m.drafts.Get(sid); d != "" {
		return d
	}
	if sm := m.state.Sessions[sid]; sm != nil && sm.Draft != "" {
		return sm.Draft
	}
	return ""
}

func (m *Model) setDraft(sid, text string) {
	m.drafts.Set(sid, text)
	m.setCursor(sid, len([]rune(text)))
	m.reduce(reducer.DraftMsg{SessionID: sid, Text: text})
}

func (m *Model) setDraftFromHistory(sid, text string) {
	m.drafts.LoadHistory(sid, text)
	m.setCursor(sid, len([]rune(text)))
	m.reduce(reducer.DraftMsg{SessionID: sid, Text: text})
}

// focusContext returns the active keymap focus layer, ordered by priority:
// CtxModal > CtxAutocomplete > CtxDashboard > CtxPrompt > CtxScrollback.
func (m *Model) focusContext() keymap.KeyContext {
	switch {
	case m.perm != nil || m.ask != nil || m.plan != nil || m.rewind != nil:
		return keymap.CtxModal
	case m.paletteKind != paletteNone:
		return keymap.CtxAutocomplete
	case m.state.View == reducer.ViewDashboard:
		return keymap.CtxDashboard
	case m.promptFocused:
		return keymap.CtxPrompt
	default:
		return keymap.CtxScrollback
	}
}
