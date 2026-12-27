package app

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/crayonlu/wonderful/internal/wfrun"
	"github.com/crayonlu/wonderful/server/interactions"
	"github.com/crayonlu/wonderful/server/transport"
)

type interactionResult struct {
	Outcome  string
	OptionID string
	Answers  []wfrun.AskAnswerView
	Reason   string
	Comment  string
}

func (s *Server) sessionPermBridge(sessionID string) *wfrun.ACPPermissionBridge {
	s.permMu.Lock()
	defer s.permMu.Unlock()
	if b, ok := s.permBridges[sessionID]; ok {
		return b
	}
	b := &wfrun.ACPPermissionBridge{
		Memory: wfrun.NewApprovalMemory(true),
		Ask: func(ctx context.Context, prompt wfrun.PermissionPrompt) (wfrun.PermissionDecision, error) {
			payload, _ := json.Marshal(prompt)
			res, err := s.openAndWaitInteraction(ctx, sessionID, "permission", prompt.ToolCallID, payload)
			if err != nil {
				return wfrun.PermissionDecision{Outcome: "cancelled"}, err
			}
			if res.Outcome != "selected" && res.OptionID == "" {
				return wfrun.PermissionDecision{Outcome: "cancelled"}, nil
			}
			return wfrun.PermissionDecision{Outcome: "selected", OptionID: res.OptionID}, nil
		},
	}
	s.permBridges[sessionID] = b
	return b
}

func (s *Server) seamsForSession(sessionID string) wfrun.SessionSeams {
	return wfrun.SessionSeams{
		Approver: s.sessionPermBridge(sessionID).Approver(),
		Ask: func(ctx context.Context, qs []wfrun.AskQuestionView) (wfrun.AskOutcomeView, error) {
			payload, _ := json.Marshal(map[string]any{"questions": qs})
			res, err := s.openAndWaitInteraction(ctx, sessionID, "ask", "", payload)
			if err != nil {
				if errors.Is(ctx.Err(), context.Canceled) {
					return wfrun.AskOutcomeView{Outcome: "cancelled", Reason: "turn cancelled"}, nil
				}
				return wfrun.AskOutcomeView{Outcome: "timed_out"}, nil
			}
			switch res.Outcome {
			case "answered":
				return wfrun.AskOutcomeView{Outcome: "answered", Answers: res.Answers}, nil
			case "timed_out":
				return wfrun.AskOutcomeView{Outcome: "timed_out"}, nil
			case "no_response":
				return wfrun.AskOutcomeView{Outcome: "no_response"}, nil
			default:
				return wfrun.AskOutcomeView{Outcome: "cancelled", Reason: firstNonEmpty(res.Reason, res.Outcome)}, nil
			}
		},
		OnSubagent: func(ev wfrun.SubagentEventView) {
			s.handleSubagentEvent(sessionID, ev)
		},
		OnStateChange: func(_ wfrun.RuntimeState) {
			s.recomputeRoster()
		},
		PlanReview: func(ctx context.Context, v wfrun.PlanReviewView) (wfrun.PlanReviewDecision, error) {
			payload, _ := json.Marshal(map[string]any{
				"planFile": v.PlanFile, "planText": v.PlanText, "source": v.Source,
			})
			res, err := s.openAndWaitInteraction(ctx, sessionID, "plan", "", payload)
			if err != nil {
				return wfrun.PlanReviewDecision{Decision: "quit"}, nil
			}
			switch res.Outcome {
			case "approve":
				return wfrun.PlanReviewDecision{Decision: "approve"}, nil
			case "request_changes":
				return wfrun.PlanReviewDecision{Decision: "request_changes", Comment: res.Comment}, nil
			default:
				return wfrun.PlanReviewDecision{Decision: "quit"}, nil
			}
		},
	}
}

func (s *Server) openAndWaitInteraction(ctx context.Context, sessionID, kind, toolCallID string, payload json.RawMessage) (interactionResult, error) {
	seq := s.intSeq.Add(1)
	in := s.interactions.Open(interactions.Interaction{
		ID:        sessionID + "-int-" + itoa64(time.Now().UnixNano()+seq),
		SessionID: sessionID, Kind: kind, ToolCallID: toolCallID, Payload: payload,
	})
	outCh := make(chan interactionResult, 1)
	s.waitMu.Lock()
	s.waiters[in.ID] = outCh
	s.waitMu.Unlock()
	defer func() {
		s.waitMu.Lock()
		delete(s.waiters, in.ID)
		s.waitMu.Unlock()
	}()

	// Notify all attached clients via extension broadcast AND ACP reverse request.
	attached := s.attachedClients(sessionID)
	s.notifyAllAttached(sessionID, "_com.wonderful/interaction/requested", map[string]any{
		"sessionId": sessionID, "interaction": in,
	})
	if kind == "plan" {
		var p struct {
			PlanFile string `json:"planFile"`
			PlanText string `json:"planText"`
			Source   string `json:"source"`
		}
		_ = json.Unmarshal(payload, &p)
		for _, cl := range attached {
			_ = cl.Notify("_com.wonderful/session/plan_review", map[string]any{
				"sessionId": sessionID, "interactionId": in.ID,
				"planFile": p.PlanFile, "planText": p.PlanText, "source": p.Source,
			})
		}
	}
	if kind == "permission" {
		var p wfrun.PermissionPrompt
		_ = json.Unmarshal(payload, &p)
		acpParams := permissionToACP(sessionID, in.ID, p)
		for _, c := range attached {
			go func(c *transport.Conn) {
				r, jerr, err := c.Request(ctx, "session/request_permission", acpParams)
				if err != nil {
					return
				}
				var dec struct {
					Outcome struct {
						Outcome  string `json:"outcome"`
						OptionID string `json:"optionId"`
					} `json:"outcome"`
				}
				if jerr != nil || json.Unmarshal(r, &dec) != nil {
					return
				}
				s.completeInteraction(sessionID, in.ID, interactionResult{
					Outcome: dec.Outcome.Outcome, OptionID: dec.Outcome.OptionID,
				}, true)
			}(c)
		}
	}
	s.recomputeRoster()

	timeout := s.opts.InteractionTimeout
	if timeout <= 0 {
		timeout = 10 * time.Minute
	}
	tctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	select {
	case res := <-outCh:
		return res, nil
	case <-tctx.Done():
		// Close interaction and notify all clients to dismiss the modal.
		s.completeInteraction(sessionID, in.ID, interactionResult{Outcome: "cancelled", Reason: tctx.Err().Error()}, false)
		if ctx.Err() != nil {
			return interactionResult{}, ctx.Err()
		}
		return interactionResult{Outcome: "timed_out"}, nil
	}
}

// completeInteraction runs CAS Resolve and delivers the result once.
func (s *Server) completeInteraction(sessionID, id string, res interactionResult, checkOption bool) interactions.ResolveResult {
	s.waitMu.Lock()
	outCh, hasWaiter := s.waiters[id]
	s.waitMu.Unlock()
	r, err := s.interactions.Resolve(sessionID, id, func() error {
		if hasWaiter {
			select {
			case outCh <- res:
			default:
			}
		}
		return nil
	})
	_ = err
	return r
}

func (s *Server) resolveClientInteraction(sessionID, id string, raw json.RawMessage) (interactions.ResolveResult, *protoErrorAlias) {
	if raw == nil {
		raw = json.RawMessage(`{}`)
	}
	var obj struct {
		OptionID string                `json:"optionId"`
		Outcome  json.RawMessage       `json:"outcome"`
		Decision json.RawMessage       `json:"decision"`
		Answers  []wfrun.AskAnswerView `json:"answers"`
		Reason   string                `json:"reason"`
		Comment  string                `json:"comment"`
	}
	_ = json.Unmarshal(raw, &obj)
	res := interactionResult{Outcome: "answered", OptionID: obj.OptionID, Answers: obj.Answers, Reason: obj.Reason, Comment: obj.Comment}
	// ACP nested {outcome:{outcome:"selected", optionId}} or flat outcome
	// string; plan approvals send "decision" for backwards compatibility (0844).
	for _, candidate := range []json.RawMessage{obj.Outcome, obj.Decision} {
		if len(candidate) == 0 {
			continue
		}
		var str string
		if json.Unmarshal(candidate, &str) == nil {
			if str != "" {
				res.Outcome = str
			}
		} else {
			var nested struct {
				Outcome  string `json:"outcome"`
				OptionID string `json:"optionId"`
			}
			if json.Unmarshal(candidate, &nested) == nil {
				if nested.Outcome != "" {
					res.Outcome = nested.Outcome
				}
				if nested.OptionID != "" {
					res.OptionID = nested.OptionID
				}
			}
		}
		if len(obj.Outcome) > 0 {
			break // explicit "outcome" wins over legacy "decision"
		}
	}
	if obj.OptionID != "" {
		// Validate optionId against the pending interaction's offered options.
		openList := s.interactions.OpenForSession(sessionID)
		found := false
		for _, in := range openList {
			if in.ID != id {
				continue
			}
			found = true
			var pp wfrun.PermissionPrompt
			if in.Kind == "permission" && json.Unmarshal(in.Payload, &pp) == nil {
				valid := false
				for _, opt := range pp.Options {
					if opt.OptionID == obj.OptionID {
						valid = true
						break
					}
				}
				if !valid {
					return interactions.ResolveResult{}, &protoErrorAlias{code: -32602, wf: "WF8102", msg: "unknown optionId " + obj.OptionID}
				}
			}
		}
		if !found {
			// Already closed: return idempotent AlreadyClosed result.
		}
	}
	if res.OptionID != "" {
		res.Outcome = "selected"
	}
	return s.completeInteraction(sessionID, id, res, true), nil
}

func permissionToACP(sessionID, interactionID string, p wfrun.PermissionPrompt) map[string]any {
	toolKind := p.ToolKind
	if toolKind == "" {
		toolKind = wfrun.ACPToolKind(p.Kind)
	}
	tc := map[string]any{
		"toolCallId": firstNonEmpty(p.ToolCallID, p.Title),
		"title":      firstNonEmpty(p.Title, p.Kind+" "+p.Target),
		"kind":       toolKind,
		"rawInput":   p.Target,
	}
	if p.Kind == "fs_write" || p.Kind == "fs_edit" {
		tc["locations"] = []map[string]any{{"path": p.Target}}
	}
	return map[string]any{
		"sessionId": sessionID,
		"toolCall":  tc,
		"options":   p.Options,
		"_meta": map[string]any{
			"com.wonderful/interactionId": interactionID,
			"com.wonderful/scope":         p.Scope,
			"com.wonderful/target":        p.Target,
		},
	}
}
