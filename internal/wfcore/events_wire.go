package wfcore

import "encoding/json"

// --- stable wire format ------------------------------------------------------

type wireAgentEvent struct {
	Schema     string `json:"schema"`
	Type       string `json:"type"`
	Generation uint64 `json:"generation,omitempty"`
	Text       string `json:"text,omitempty"`
	ToolID     string `json:"tool_id,omitempty"`
	Name       string `json:"name,omitempty"`
	CallID     string `json:"call_id,omitempty"`
	Outcome    string `json:"outcome,omitempty"`
	OK         *bool  `json:"ok,omitempty"`
	Reason     string `json:"reason,omitempty"`
	Code       string `json:"code,omitempty"`
	Percent    int    `json:"percent,omitempty"`
	Tokens     uint64 `json:"tokens,omitempty"`
	Window     uint64 `json:"window,omitempty"`
	Kind       string `json:"kind,omitempty"`
	Payload    any    `json:"payload,omitempty"`
}

// MarshalAgentEvent serialises a live event to the stable wf.event.v1 bytes.
func MarshalAgentEvent(ev AgentEvent) ([]byte, error) {
	w := wireAgentEvent{Schema: EventSchema}
	switch v := ev.(type) {
	case StepStarted:
		w.Type, w.Generation = "step_started", uint64(v.Gen)
	case AgentTurnStarted:
		w.Type, w.Generation = "turn_started", uint64(v.Gen)
	case TextDelta:
		w.Type, w.Generation, w.Text = "text_delta", uint64(v.Gen), v.Text
	case ThinkingDelta:
		w.Type, w.Generation, w.Text = "thinking_delta", uint64(v.Gen), v.Text
	case ToolStarted:
		w.Type, w.Generation, w.ToolID, w.Name = "tool_started", uint64(v.Gen), string(v.ID), v.Name
	case ToolFinished:
		ok := v.OK
		w.Type, w.Generation, w.ToolID, w.Name, w.OK = "tool_finished", uint64(v.Gen), string(v.ID), v.Name, &ok
	case ToolProgressed:
		w.Type, w.Generation, w.ToolID, w.Kind, w.Payload = "tool_progress", uint64(v.Gen), string(v.ID), v.Kind, v.Payload
	case AgentTurnFinished:
		w.Type, w.Generation, w.Reason = "turn_finished", uint64(v.Gen), string(v.Reason.Kind)
	case ErrorEvent:
		w.Type, w.Code = "error", string(v.Code)
	case QuestionAsked:
		w.Type, w.CallID = "question_asked", v.CallID
	case QuestionAnswered:
		w.Type, w.CallID, w.Outcome = "question_answered", v.CallID, v.Outcome
	case ContextUsageWarn:
		w.Type, w.Percent, w.Tokens, w.Window = "context_usage_warn", v.Percent, v.Tokens, v.Window
	default:
		w.Type = "unknown"
	}
	return json.Marshal(w)
}
