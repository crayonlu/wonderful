package app

import (
	"encoding/json"
	"errors"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/client"
	"github.com/crayonlu/wonderful/tui/planreview"
	"github.com/crayonlu/wonderful/tui/prompt"
	"github.com/crayonlu/wonderful/tui/reducer"
)

func (m *Model) handleInbound(in client.Inbound) []tea.Cmd {
	switch in.Kind {
	case client.InboundNotification:
		switch in.Method {
		case "_com.wonderful/roster/changed":
			return m.handleRosterChanged(in.Params)
		case "_com.wonderful/interaction/requested":
			return m.handleInteractionRequested(in.Params)
		case "_com.wonderful/session/plan_review":
			return m.handlePlanReviewNotification(in.Params)
		case "_com.wonderful/interaction/resolved":
			return m.handleInteractionResolved(in.Params)
		case "session/update":
			m.handleSessionUpdate(in.Params)
		}
	case client.InboundRequest:
		if in.Method == "session/request_permission" {
			return m.handlePermissionRequest(in.ID, in.Params)
		}
	case client.InboundResponseErr:
		if in.Err != nil {
			m.pushError(in.Err)
		}
	case client.InboundLagged:
		m.pushError(errors.New("WF0819: inbound lagged, resyncing session"))
		return []tea.Cmd{m.syncOnReady(m.tr.Generation())}
	case client.InboundSessionReload:
		var p struct {
			SessionID string `json:"sessionId"`
		}
		if json.Unmarshal(in.Params, &p) == nil && p.SessionID != "" {
			m.reduce(reducer.ClearSessionEntriesMsg{SessionID: p.SessionID})
		}
	}
	return nil
}

func (m *Model) handleRosterChanged(raw json.RawMessage) []tea.Cmd {
	var p struct {
		Upserted []reducer.RosterRow `json:"upserted"`
		Removed  []string            `json:"removed"`
	}
	if json.Unmarshal(raw, &p) != nil {
		return nil
	}
	m.reduce(reducer.RosterChangedMsg{Upserts: p.Upserted, Removed: p.Removed})
	for _, r := range p.Upserted {
		if r.Pinned {
			m.dashPinned[r.SessionID] = true
		} else {
			delete(m.dashPinned, r.SessionID)
		}
	}
	for _, id := range p.Removed {
		delete(m.dashPinned, id)
	}
	return nil
}

func (m *Model) handleSessionUpdate(raw json.RawMessage) {
	var p struct {
		SessionID string          `json:"sessionId"`
		Update    json.RawMessage `json:"update"`
		Meta      map[string]any  `json:"_meta"`
	}
	if json.Unmarshal(raw, &p) != nil || p.SessionID == "" {
		return
	}
	var seq uint64
	if f, ok := p.Meta["com.wonderful/seq"].(float64); ok && f > 0 {
		seq = uint64(f)
	}
	m.reduce(reducer.ServerUpdateMsg{
		SessionID: p.SessionID, Update: p.Update, Seq: seq,
		Generation: m.tr.Generation(),
	})
}

func (m *Model) handleInteractionRequested(raw json.RawMessage) []tea.Cmd {
	var p struct {
		SessionID   string              `json:"sessionId"`
		Interaction reducer.Interaction `json:"interaction"`
	}
	if json.Unmarshal(raw, &p) != nil || p.Interaction.ID == "" {
		return nil
	}
	return m.openInteraction(p.Interaction, nil)
}

func (m *Model) handlePlanReviewNotification(raw json.RawMessage) []tea.Cmd {
	var p struct {
		SessionID     string `json:"sessionId"`
		InteractionID string `json:"interactionId"`
		PlanFile      string `json:"planFile"`
		PlanText      string `json:"planText"`
		Source        string `json:"source"`
	}
	if json.Unmarshal(raw, &p) != nil {
		return nil
	}
	if m.plan != nil && m.plan.InteractionID == p.InteractionID {
		m.plan.PlanFile = firstNonEmpty(p.PlanFile, m.plan.PlanFile)
		m.plan.PlanText = firstNonEmpty(p.PlanText, m.plan.PlanText)
		return nil
	}
	m.plan = &planreview.PlanReviewModalModel{
		InteractionID: p.InteractionID, SessionID: p.SessionID,
		PlanFile: p.PlanFile, PlanText: p.PlanText,
	}
	return nil
}

func (m *Model) handlePermissionRequest(id json.RawMessage, raw json.RawMessage) []tea.Cmd {
	var p struct {
		SessionID string `json:"sessionId"`
		ToolCall  struct {
			ToolCallID string          `json:"toolCallId"`
			Title      string          `json:"title"`
			Kind       string          `json:"kind"`
			RawInput   json.RawMessage `json:"rawInput"`
			Locations  []struct {
				Path string `json:"path"`
			} `json:"locations"`
		} `json:"toolCall"`
		Options []prompt.PermissionOption `json:"options"`
		Meta    map[string]any            `json:"_meta"`
	}
	if json.Unmarshal(raw, &p) != nil {
		return nil
	}
	interID, _ := p.Meta["com.wonderful/interactionId"].(string)
	if interID == "" {
		interID = string(id)
	}
	m.acpReqIDs[interID] = id
	paths := make([]string, 0, len(p.ToolCall.Locations))
	for _, loc := range p.ToolCall.Locations {
		paths = append(paths, loc.Path)
	}
	metaTarget, _ := p.Meta["com.wonderful/target"].(string)
	cmdText := firstNonEmpty(metaTarget, rawInputText(p.ToolCall.RawInput), p.ToolCall.Title)
	if cmdText == "" && len(paths) > 0 {
		cmdText = paths[0]
	}
	cmdText = firstNonEmpty(cmdText, p.ToolCall.ToolCallID)
	payload, _ := json.Marshal(map[string]any{
		"kind": p.ToolCall.Kind, "title": p.ToolCall.Title,
		"target": cmdText, "toolCallId": p.ToolCall.ToolCallID, "options": p.Options,
	})
	inter := reducer.Interaction{
		ID: interID, SessionID: p.SessionID, Kind: "permission",
		ToolCallID: p.ToolCall.ToolCallID, Payload: payload,
	}
	// Prefer the richer ACP modal fields when the reverse request arrives.
	if m.perm == nil || m.perm.InteractionID != interID {
		m.perm = &prompt.PermissionModalModel{
			InteractionID: interID, SessionID: p.SessionID,
			ToolCallID: p.ToolCall.ToolCallID, Title: p.ToolCall.Title,
			Kind: p.ToolCall.Kind, CommandText: cmdText,
			Locations: paths, Options: p.Options,
		}
		m.selectDefaultPermissionOption(m.perm)
	}
	m.reduce(reducer.InteractionRequestedMsg{Interaction: inter})
	return nil
}

// rawInputText extracts a human-readable target from an ACP rawInput field,
// never exposing opaque ToolCallIDs as commands (0844).
func rawInputText(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var obj map[string]any
	if json.Unmarshal(raw, &obj) == nil {
		for _, k := range []string{"command", "cmd", "path", "filePath", "query"} {
			if v, ok := obj[k].(string); ok && strings.TrimSpace(v) != "" {
				return v
			}
		}
	}
	return strings.TrimSpace(string(raw))
}

func (m *Model) openInteraction(inter reducer.Interaction, acpID json.RawMessage) []tea.Cmd {
	if acpID != nil {
		m.acpReqIDs[inter.ID] = acpID
	}
	switch inter.Kind {
	case "permission":
		if m.perm != nil && m.perm.InteractionID == inter.ID {
			return nil
		}
		var p struct {
			Kind       string                    `json:"kind"`
			Title      string                    `json:"title"`
			Target     string                    `json:"target"`
			Options    []prompt.PermissionOption `json:"options"`
			ToolCallID string                    `json:"toolCallId"`
		}
		_ = json.Unmarshal(inter.Payload, &p)
		m.perm = &prompt.PermissionModalModel{
			InteractionID: inter.ID, SessionID: inter.SessionID,
			ToolCallID: firstNonEmpty(p.ToolCallID, inter.ToolCallID),
			Title:      p.Title, Kind: p.Kind, CommandText: p.Target,
			Options: p.Options,
		}
		m.selectDefaultPermissionOption(m.perm)
	case "ask":
		if m.ask != nil && m.ask.InteractionID == inter.ID {
			return nil
		}
		var p struct {
			Questions []prompt.AskQuestion `json:"questions"`
		}
		_ = json.Unmarshal(inter.Payload, &p)
		modal := prompt.NewAskModal(inter.ID, inter.SessionID, p.Questions)
		m.ask = &modal
	case "plan", "plan_review":
		if m.plan != nil && m.plan.InteractionID == inter.ID {
			return nil
		}
		var p struct {
			PlanFile string `json:"planFile"`
			PlanText string `json:"planText"`
		}
		_ = json.Unmarshal(inter.Payload, &p)
		m.plan = &planreview.PlanReviewModalModel{
			InteractionID: inter.ID, SessionID: inter.SessionID,
			PlanFile: p.PlanFile, PlanText: p.PlanText,
		}
	}
	m.reduce(reducer.InteractionRequestedMsg{Interaction: inter})
	return nil
}

func (m *Model) handleInteractionResolved(raw json.RawMessage) []tea.Cmd {
	var p struct {
		InteractionID string `json:"interactionId"`
	}
	if json.Unmarshal(raw, &p) != nil || p.InteractionID == "" {
		return nil
	}
	matched := false
	if m.perm != nil && m.perm.InteractionID == p.InteractionID {
		m.perm = nil
		matched = true
	}
	if m.ask != nil && m.ask.InteractionID == p.InteractionID {
		m.ask = nil
		matched = true
	}
	if m.plan != nil && m.plan.InteractionID == p.InteractionID {
		m.plan = nil
		matched = true
	}
	if matched {
		m.setNotice("Interaction resolved by another client")
	}
	delete(m.acpReqIDs, p.InteractionID)
	m.reduce(reducer.InteractionResolvedMsg{InteractionID: p.InteractionID})
	return nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
