package app

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/client"
	"github.com/crayonlu/wonderful/tui/dashboard"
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

// opResultMsg carries the decoded result of a user-invoked _com.wonderful/op/call
// (0837). Background discovery calls use syncDoneMsg and never reach the transcript.
type opResultMsg struct {
	sessionID string
	op        string
	args      json.RawMessage
	result    json.RawMessage
	err       error
	chooser   *pickerModal
}

// actionDoneMsg carries the result of a protocol call.
type actionDoneMsg struct {
	method    string
	sessionID string
	err       error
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

// resumeListMsg carries session/list rows for the 0851 resume picker.
type resumeListMsg struct {
	sessions []resumeSession
	err      error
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
	if m.deleteArmedID != "" || m.deleteSlashArmedSID != "" || m.dashDeleteMsg != "" {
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
// there is active work or an armed delete confirmation. update's defer calls
// it after every message so server-driven state changes re-arm a stopped chain
// without waiting for key or mouse input.
func (m *Model) spinnerTickCmd() tea.Cmd {
	if m.headless || m.tickRunning || !m.hasActiveWork() {
		return nil
	}
	m.tickRunning = true
	return tea.Tick(tickInterval, func(time.Time) tea.Msg { return tickMsg{} })
}

// update implements the core message switch for tea.Model; the exported Update
// wrapper in view_clear.go adds the view-change tea.ClearScreen command (0856).
func (m *Model) update(msg tea.Msg) (_ tea.Model, cmd tea.Cmd) {
	defer func() {
		cmd = tea.Batch(cmd, m.spinnerTickCmd(), m.statusLineTimerCmd(), m.maybeRunStatusLine())
	}()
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
		if v.err == nil {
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
		firstSync := !m.synced
		if v.err == nil {
			m.synced = true
		}
		m.syncTurnTimers()
		if v.err == nil && firstSync {
			if cmd := m.launchIntent(); cmd != nil {
				return m, cmd
			}
		}
		return m, nil
	case sessionCreatedMsg:
		if m.promptAttachments != nil && len(m.promptAttachments["dash"]) > 0 {
			m.promptAttachments[v.sessionID] = append(m.promptAttachments[v.sessionID], m.promptAttachments["dash"]...)
			delete(m.promptAttachments, "dash")
		}
		m.tr.TrackSession(v.sessionID)
		m.reduce(reducer.SelectSessionMsg{SessionID: v.sessionID})
		m.syncSessionState(v.sessionID)
		return m, tea.Batch(m.syncSession(v.sessionID), m.submitPendingPrompt(v.sessionID))
	case promptResultMsg:
		if v.err != nil {
			m.reportError(v.err)
		}
		return m, nil
	case opResultMsg:
		if v.op == "model.list" {
			// A dismissed or replaced chooser owns neither a transcript row
			// nor the right to close the currently active overlay.
			p := m.modelChooser()
			if p == nil || p != v.chooser {
				return m, nil
			}
			if v.err != nil {
				if p == m.picker {
					m.picker = nil
				} else {
					m.closePalette()
				}
				m.reportError(v.err)
				return m, nil
			}
			p.Loading = false
			p.Items = parseModelList(v.result)
			m.modelCatalog, m.catalogSession = p.Items, v.sessionID
			return m, nil
		}
		if v.err != nil {
			m.reportError(v.err)
			return m, nil
		}
		m.applyOpState(v.sessionID, v.op, v.args, v.result)
		if v.op == "model.set" {
			m.setNotice("Model updated")
			return m, nil
		}
		kind, text := FormatOpResult(v.op, v.args, v.result)
		if text != "" {
			m.reduce(reducer.AppendEntryMsg{SessionID: v.sessionID, Kind: kind, Text: text})
		}
		return m, nil
	case resumeListMsg:
		if v.err != nil {
			m.picker = nil
			m.reportError(v.err)
			return m, nil
		}
		if m.picker != nil && m.picker.Kind == pickerKindResume {
			m.picker.Items = resumePickerItems(v.sessions, m.state)
			m.picker.Selected = 0
		}
		return m, nil
	case tea.MouseWheelMsg:
		m.handleMouseWheel(v)
		return m, nil
	case tea.MouseClickMsg:
		return m, m.handleMouseClick(v)
	case tea.PasteMsg:
		return m, m.handlePaste(v)
	case tea.MouseMotionMsg:
		return m, m.handleMouseMotion(v)
	case tea.ImageSupportMsg:
		vs := v
		m.imgSupport = &vs
		return m, nil
	case imageLoadedMsg:
		m.handleImageLoaded(v)
		return m, nil
	case hoverSettleMsg:
		return m, m.handleHoverSettle(v)
	case clipboardImagePasteMsg:
		if v.imagePath != "" {
			m.addAttachment(v.key, v.imagePath)
		} else if strings.TrimSpace(v.text) != "" {
			if v.key == "dash" || m.state.View == reducer.ViewDashboard {
				m.dashDraft = m.dashDraft + v.text
				m.setDashCursor(len([]rune(m.dashDraft)))
				m.dashFocus = dashboard.ZoneDispatch
			} else {
				sid := m.activeSessionID()
				m.setDraft(sid, m.draftOf(sid)+v.text)
				m.setCursor(sid, len([]rune(m.draftOf(sid))))
			}
			m.setNotice("Pasted text from clipboard")
		} else if v.err != nil {
			m.setNotice(oneLineText(v.err.Error()))
		}
		return m, nil
	case imageCopyResultMsg:
		if v.err != nil {
			m.setNotice(oneLineText(v.err.Error()))
		} else {
			m.setNotice("Copied image to clipboard")
		}
		return m, nil
	case imageOpenResultMsg:
		if v.err != nil {
			m.setNotice("WF8128: could not open image viewer: " + oneLineText(v.err.Error()))
		}
		return m, nil
	case actionDoneMsg:
		if v.err != nil {
			m.reportError(v.err)
			return m, nil
		}
		if v.method == "session/delete" {
			sid := v.sessionID
			prevIdx := m.selected
			m.promptFocused = false
			if sid != "" {
				next := *m.state
				next.Roster = maps.Clone(m.state.Roster)
				delete(next.Roster, sid)
				if m.state.Sessions != nil {
					next.Sessions = maps.Clone(m.state.Sessions)
					delete(next.Sessions, sid)
				}
				if next.ActiveSessionID == sid {
					next.ActiveSessionID = ""
				}
				m.state = &next
				m.selected = prevIdx
				m.clampDashboardSelectionToEntry(prevIdx)
			} else {
				m.highlightDashboardSession()
			}
			m.disarmDeleteAll()
			m.setView(reducer.ViewDashboard)
			if m.dashFocus != dashboard.ZoneDispatch {
				m.dashFocus = dashboard.ZoneList
			}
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
		if v.result.Success {
			sid := m.rewindID
			m.reduce(reducer.ClearSessionEntriesMsg{SessionID: sid})
			return m, m.syncSession(sid)
		}
		return m, nil
	case statusLineResultMsg:
		m.applyStatusLineResult(v)
		return m, nil
	case statusLineTickMsg:
		m.statusLineTimerArmed = false
		m.statusLineDebounceArmed = false
		return m, nil
	case tickMsg:
		m.tickRunning = false
		m.spinnerFrame = (m.spinnerFrame + 1) % len(spinnerFrames)
		if m.deleteArmedID != "" && m.deleteArmedUntil > 0 && m.now().UnixMilli() > m.deleteArmedUntil {
			m.deleteArmedID = ""
			m.deleteArmedUntil = 0
		}
		if m.deleteSlashArmedSID != "" && m.deleteSlashArmedUntil > 0 && m.now().UnixMilli() > m.deleteSlashArmedUntil {
			m.disarmDeleteSlash()
			m.setNotice("")
		}
		if m.dashDeleteMsg != "" && m.dashDeleteMsgUntil > 0 && m.now().UnixMilli() > m.dashDeleteMsgUntil {
			m.dashDeleteMsg = ""
			m.dashDeleteMsgUntil = 0
		}
		return m, nil
	case tea.KeyPressMsg:
		m.notice = ""
		_, cmd = m.handleKey(v)
		return m, cmd
	}
	return m, nil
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
		m.modelCatalog, m.catalogSession = nil, ""
		sync := m.syncOnReady(ev.Generation)
		if p := m.modelChooser(); p != nil {
			// Keep the typed filter, but invalidate any previous connection's reply.
			fresh := *p
			fresh.Items, fresh.Selected, fresh.Loading = nil, 0, true
			if p == m.picker {
				m.picker = &fresh
			} else {
				m.argBox = &fresh
				m.paletteSelected = 0
			}
			return tea.Batch(sync, m.opCall(fresh.SessionID, "model.list", nil))
		}
		return sync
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
	case m.perm != nil || m.ask != nil || m.plan != nil || m.rewind != nil || m.picker != nil:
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
