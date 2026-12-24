// Package wfacp implements the ACP v1 server and JSON-RPC SDK surface (issue
// 0702). Both share one event mapping layer so they never see different truths.
package wfacp

import (
	"encoding/json"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfheadless"
)

// ACP protocol version (v1).
const ProtocolVersion = 1

// ContentBlock is a text block in a session update.
type ContentBlock struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
}

// SessionUpdate is one notification payload.
type SessionUpdate struct {
	SessionUpdate string        `json:"sessionUpdate"`
	Content       *ContentBlock `json:"content,omitempty"`
	ToolCallID    string        `json:"toolCallId,omitempty"`
	Title         string        `json:"title,omitempty"`
	Kind          string        `json:"kind,omitempty"`
	Status        string        `json:"status,omitempty"`
	RawOutput     string        `json:"rawOutput,omitempty"`
}

// MapEvent is the pure AgentEvent -> SessionUpdate mapping. The bool reports
// whether the event produces a session/update at all.
func MapEvent(ev wfcore.AgentEvent) (SessionUpdate, bool) {
	switch e := ev.(type) {
	case wfcore.TextDelta:
		if e.Text == "" {
			return SessionUpdate{}, false
		}
		return SessionUpdate{
			SessionUpdate: "agent_message_chunk",
			Content:       &ContentBlock{Type: "text", Text: e.Text},
		}, true
	case wfcore.ToolStarted:
		title := e.Name
		if title == "" {
			title = string(e.ID)
		}
		return SessionUpdate{
			SessionUpdate: "tool_call", ToolCallID: string(e.ID), Title: title,
			Kind: "other", Status: "in_progress",
		}, true
	case wfcore.ToolFinished:
		status := "completed"
		if !e.OK {
			status = "failed"
		}
		return SessionUpdate{
			SessionUpdate: "tool_call_update", ToolCallID: string(e.ID), Status: status,
		}, true
	default:
		// Turn boundaries, errors and usage warnings are carried by the prompt
		// response, never as duplicate session/update notifications.
		return SessionUpdate{}, false
	}
}

// MapStopReason maps an exit kind to an ACP stop reason.
func MapStopReason(kind wfcore.ExitKind) string {
	switch kind {
	case wfcore.ExitStop:
		return "end_turn"
	case wfcore.ExitInterrupted:
		return "cancelled"
	case wfcore.ExitMaxTurns:
		return "max_turn_requests"
	case wfcore.ExitBudgetExceeded:
		return "max_tokens"
	default:
		return "end_turn"
	}
}

// MapHeadlessStop maps a headless stop reason string to ACP.
func MapHeadlessStop(sr wfheadless.StopReason) string {
	switch sr {
	case wfheadless.StopReasonStop:
		return "end_turn"
	case wfheadless.StopReasonInterrupted:
		return "cancelled"
	case wfheadless.StopReasonMaxTurns:
		return "max_turn_requests"
	case wfheadless.StopReasonBudgetExceeded:
		return "max_tokens"
	default:
		return "end_turn"
	}
}

func rawJSON(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}
