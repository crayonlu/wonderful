package app

import (
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/keymap"
	"github.com/crayonlu/wonderful/tui/planreview"
	"github.com/crayonlu/wonderful/tui/prompt"
	"github.com/crayonlu/wonderful/tui/reducer"
	"github.com/crayonlu/wonderful/tui/rewind"
)

func keyFromTea(k tea.KeyPressMsg) prompt.Key {
	switch k.String() {
	case "up":
		return prompt.Key{Kind: prompt.KeyUp}
	case "down":
		return prompt.Key{Kind: prompt.KeyDown}
	case "left":
		return prompt.Key{Kind: prompt.KeyLeft}
	case "right":
		return prompt.Key{Kind: prompt.KeyRight}
	case "enter":
		return prompt.Key{Kind: prompt.KeyEnter}
	case "tab":
		return prompt.Key{Kind: prompt.KeyTab}
	case "esc":
		return prompt.Key{Kind: prompt.KeyEsc}
	case "backspace":
		return prompt.Key{Kind: prompt.KeyBackspace}
	case "space", " ":
		return prompt.Key{Kind: prompt.KeySpace}
	default:
		if text := printable(k); text != "" {
			r, _ := utf8.DecodeRuneInString(text)
			return prompt.Key{Kind: prompt.KeyChar, Char: r}
		}
		return prompt.Key{}
	}
}

func (m *Model) handlePermissionKey(k tea.KeyPressMsg) tea.Cmd {
	if m.perm == nil || m.perm.Closed {
		m.perm = nil
		return nil
	}
	if k.String() == "pgup" || k.Code == tea.KeyPgUp {
		m.perm.ScrollOffset = max(m.perm.ScrollOffset-max(m.permDetailRows, 1), 0)
		return nil
	}
	if k.String() == "pgdown" || k.Code == tea.KeyPgDown {
		step := max(m.permDetailRows, 1)
		m.perm.ScrollOffset += step
		return nil
	}
	next, ans := prompt.HandlePermissionKey(*m.perm, keyFromTea(k))
	m.perm = &next
	if ans == nil {
		return nil
	}
	if next.Closed {
		m.perm = nil
	}
	return m.resolvePermission(&next, ans)
}

func (m *Model) resolvePermission(modal *prompt.PermissionModalModel, ans *prompt.PermissionAnswer) tea.Cmd {
	params := map[string]any{
		"sessionId":     modal.SessionID,
		"interactionId": modal.InteractionID,
		"outcome":       ans.Outcome,
	}
	if ans.OptionID != "" {
		params["optionId"] = ans.OptionID
	}
	acpID := m.acpReqIDs[modal.InteractionID]
	delete(m.acpReqIDs, modal.InteractionID)
	m.reduce(reducer.InteractionResolvedMsg{InteractionID: modal.InteractionID})
	return func() tea.Msg {
		ctx, cancel := callCtx()
		defer cancel()
		err := m.tr.Call(ctx, "_com.wonderful/interaction/resolve", params, nil)
		if acpID != nil {
			_ = m.tr.Respond(ctx, acpID, map[string]any{
				"outcome": map[string]any{"outcome": ans.Outcome, "optionId": ans.OptionID},
			})
		}
		return actionDoneMsg{method: "_com.wonderful/interaction/resolve", err: err}
	}
}

func (m *Model) handleAskKey(k tea.KeyPressMsg) tea.Cmd {
	if m.ask == nil || m.ask.Closed {
		m.ask = nil
		return nil
	}
	if k.String() == "shift+tab" && !m.ask.CustomActive && m.ask.Page > 0 {
		next := *m.ask
		next.Page--
		return m.applyAskStep(next, nil)
	}
	next, sub := prompt.HandleAskKey(*m.ask, keyFromTea(k))
	return m.applyAskStep(next, sub)
}

func (m *Model) applyAskStep(next prompt.AskModalModel, sub *prompt.AskSubmission) tea.Cmd {
	m.ask = &next
	if sub == nil {
		return nil
	}
	params := map[string]any{
		"sessionId":     next.SessionID,
		"interactionId": next.InteractionID,
		"outcome":       "answered",
		"answers":       sub.Answers,
	}
	if sub.Cancelled {
		params["outcome"] = "cancelled"
	}
	if next.Closed {
		m.ask = nil
	}
	m.reduce(reducer.InteractionResolvedMsg{InteractionID: next.InteractionID})
	return func() tea.Msg {
		ctx, cancel := callCtx()
		defer cancel()
		err := m.tr.Call(ctx, "_com.wonderful/interaction/resolve", params, nil)
		return actionDoneMsg{method: "_com.wonderful/interaction/resolve", err: err}
	}
}

func planKeyFromTea(k tea.KeyPressMsg) planreview.Key {
	switch k.String() {
	case "up":
		return planreview.Key{Kind: planreview.KeyUp}
	case "down":
		return planreview.Key{Kind: planreview.KeyDown}
	case "enter":
		return planreview.Key{Kind: planreview.KeyEnter}
	case "tab":
		return planreview.Key{Kind: planreview.KeyTab}
	case "esc":
		return planreview.Key{Kind: planreview.KeyEsc}
	case "backspace":
		return planreview.Key{Kind: planreview.KeyBackspace}
	default:
		if text := printable(k); text != "" {
			r, _ := utf8.DecodeRuneInString(text)
			return planreview.Key{Kind: planreview.KeyChar, Char: r}
		}
		return planreview.Key{}
	}
}

func (m *Model) handlePlanKey(k tea.KeyPressMsg) tea.Cmd {
	if m.plan.Closed {
		m.plan = nil
		return nil
	}
	next, decision := planreview.HandleKey(*m.plan, planKeyFromTea(k))
	m.plan = &next
	if decision == nil {
		return nil
	}
	params := map[string]any{
		"sessionId":     next.SessionID,
		"interactionId": next.InteractionID,
		"outcome":       decision.Decision,
		"decision":      decision.Decision,
	}
	if decision.Comment != "" {
		params["comment"] = decision.Comment
	}
	if next.Closed {
		m.plan = nil
	}
	m.reduce(reducer.InteractionResolvedMsg{InteractionID: next.InteractionID})
	return m.callCmd("_com.wonderful/interaction/resolve", params)
}

// openRewind loads checkpoints and opens the rewind picker (0827).
func (m *Model) openRewind(sid string) tea.Cmd {
	if sid == "" {
		sid = m.activeSessionID()
	}
	m.rewind = rewind.NewUI()
	m.rewindID = sid
	return func() tea.Msg {
		ctx, cancel := callCtx()
		defer cancel()
		var res struct {
			Points  []rewind.RewindPointView `json:"points"`
			CanUndo bool                     `json:"canUndo"`
		}
		err := m.tr.Call(ctx, "_com.wonderful/rewind/list", map[string]any{"sessionId": sid}, &res)
		if err != nil {
			return rewindListMsg{sessionID: sid, err: err}
		}
		return rewindListMsg{sessionID: sid, points: res.Points, canUndo: res.CanUndo}
	}
}

func (m *Model) handleRewindList(v rewindListMsg) tea.Cmd {
	if m.rewind == nil || v.sessionID != m.rewindID {
		return nil
	}
	if v.err != nil {
		m.pushError(v.err)
		m.rewind = nil
		return nil
	}
	m.rewind.SetPoints(v.points, v.canUndo)
	return nil
}

func (m *Model) handleRewindKey(k tea.KeyPressMsg) tea.Cmd {
	s := m.rewind
	act := resolveKey(keyStroke(k), keymap.CtxModal, m.vimMode)
	switch act {
	case actCancel:
		if s.Phase == rewind.PhasePicker {
			m.rewind = nil
		} else {
			s.Back()
		}
		return nil
	case actMoveUp:
		s.Move(-1)
		return nil
	case actMoveDown:
		s.Move(+1)
		return nil
	case actConfirm:
		switch s.Phase {
		case rewind.PhasePicker:
			if !s.OpenConfirm() {
				return nil
			}
			p, ok := s.SelectedPoint()
			if !ok {
				return nil
			}
			return m.rewindPreview(m.rewindID, p.EntryID)
		case rewind.PhaseConfirm:
			p, ok := s.SelectedPoint()
			if !ok {
				return nil
			}
			return m.rewindTo(m.rewindID, p.EntryID, string(s.Scope), s.Force)
		case rewind.PhaseResult:
			m.rewind = nil
		}
		return nil
	}
	switch s.Phase {
	case rewind.PhaseConfirm:
		switch strings.ToLower(printable(k)) {
		case "s":
			s.CycleScope()
		case "f":
			s.ToggleForce()
		}
	case rewind.PhaseResult:
		if s.CanUndo && strings.ToLower(printable(k)) == "u" {
			return m.rewindUndo(m.rewindID)
		}
	}
	return nil
}

func (m *Model) rewindPreview(sid string, entryID uint64) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := callCtx()
		defer cancel()
		var res struct {
			Files []string `json:"files"`
		}
		err := m.tr.Call(ctx, "_com.wonderful/rewind/preview", map[string]any{
			"sessionId": sid, "targetEntryId": entryID,
		}, &res)
		return rewindPreviewMsg{files: res.Files, err: err}
	}
}

func (m *Model) rewindTo(sid string, entryID uint64, scope string, force bool) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := callCtx()
		defer cancel()
		var res rewind.RewindResultView
		err := m.tr.Call(ctx, "_com.wonderful/rewind/to", map[string]any{
			"sessionId": sid, "targetEntryId": entryID,
			"scope": scope, "force": force,
		}, &res)
		return rewindResultMsg{result: res, err: err}
	}
}

func (m *Model) rewindUndo(sid string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := callCtx()
		defer cancel()
		var res struct {
			Success bool `json:"success"`
			CanUndo bool `json:"canUndo"`
		}
		err := m.tr.Call(ctx, "_com.wonderful/rewind/undo", map[string]any{"sessionId": sid}, &res)
		return rewindResultMsg{result: rewind.RewindResultView{
			Success: res.Success, CanUndo: res.CanUndo,
		}, err: err}
	}
}
