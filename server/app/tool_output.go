package app

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfdurable"
)

const toolResultWait = 2 * time.Second

// toolOutputContent wraps bounded tool result text as ACP tool-call content.
func toolOutputContent(text string) []map[string]any {
	return []map[string]any{{
		"type":    "content",
		"content": map[string]any{"type": "text", "text": text},
	}}
}

// toolFinishedOutputText extracts the tool result carried by a live
// tool_finished envelope. wf.event.v1 ToolFinished frames omit the body, so
// callers still fall back to the durable log when this returns empty.
func toolFinishedOutputText(ev eventEnvelopeData) string {
	return firstNonEmpty(
		ev.Text,
		payloadText(ev.Payload),
		eventContentText(ev.Content),
		rawJSONText(ev.Content),
		rawJSONText(ev.Payload),
	)
}

// rawJSONText pulls display text out of a JSON string, a {text|output} object,
// or an ACP content / content-block array.
func rawJSONText(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var obj struct {
		Text    string `json:"text"`
		Output  string `json:"output"`
		Content any    `json:"content"`
	}
	if json.Unmarshal(raw, &obj) == nil {
		if t := firstNonEmpty(obj.Text, obj.Output); t != "" {
			return t
		}
		if inner, ok := obj.Content.(map[string]any); ok {
			if t, _ := inner["text"].(string); t != "" {
				return t
			}
		}
		if t, ok := obj.Content.(string); ok && t != "" {
			return t
		}
	}
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil {
		return ""
	}
	var b strings.Builder
	for _, item := range items {
		b.WriteString(rawJSONText(item))
	}
	return b.String()
}

func toolUpdateHasText(upd map[string]any) bool {
	if upd == nil {
		return false
	}
	switch c := upd["content"].(type) {
	case []map[string]any:
		for _, item := range c {
			if inner, _ := item["content"].(map[string]any); inner != nil {
				if t, _ := inner["text"].(string); t != "" {
					return true
				}
			}
			if t, _ := item["text"].(string); t != "" {
				return true
			}
		}
	case []any:
		raw, err := json.Marshal(c)
		if err == nil && rawJSONText(raw) != "" {
			return true
		}
	case json.RawMessage:
		return rawJSONText(c) != ""
	case map[string]any:
		if t, _ := c["text"].(string); t != "" {
			return true
		}
	}
	return false
}

// enrichProjectedToolFinished attaches durable tool-result text to a live
// completed/failed tool_call_update when the wf.event.v1 frame omitted it.
// ToolFinished is published before RecordToolResults, so this waits briefly
// for the matching durable result when the tool call is already logged.
func (s *Server) enrichProjectedToolFinished(sessionID string, params map[string]any) {
	if s == nil || params == nil {
		return
	}
	upd, _ := params["update"].(map[string]any)
	if upd == nil || upd["sessionUpdate"] != "tool_call_update" {
		return
	}
	st, _ := upd["status"].(string)
	if st != "completed" && st != "failed" {
		return
	}
	if toolUpdateHasText(upd) {
		return
	}
	id, _ := upd["toolCallId"].(string)
	if id == "" {
		return
	}
	name, args, text, foundCall, foundResult := s.lookupToolOutcome(sessionID, id)
	if foundCall && !foundResult {
		deadline := time.Now().Add(toolResultWait)
		for time.Now().Before(deadline) {
			time.Sleep(5 * time.Millisecond)
			name, args, text, foundCall, foundResult = s.lookupToolOutcome(sessionID, id)
			if foundResult || !foundCall {
				break
			}
		}
	}
	outText := boundedTail(text, replayOutputCap)
	if outText == "" {
		return
	}
	content := make([]any, 0, 3)
	if diffs, ok := ToolEventToDiffContent(name, args, s.reg.cwdForSession(sessionID)); ok {
		for _, d := range diffs {
			content = append(content, d)
		}
	}
	for _, block := range toolOutputContent(outText) {
		content = append(content, block)
	}
	upd["content"] = content
}

type toolOutcome struct {
	name        string
	args        json.RawMessage
	text        string
	foundCall   bool
	foundResult bool
}

func (s *Server) lookupToolOutcome(sessionID, toolCallID string) (name string, args json.RawMessage, text string, foundCall, foundResult bool) {
	out := s.scanToolOutcome(sessionID, toolCallID)
	return out.name, out.args, out.text, out.foundCall, out.foundResult
}

func (s *Server) scanToolOutcome(sessionID, toolCallID string) toolOutcome {
	var out toolOutcome
	if s == nil || s.reg == nil {
		return out
	}
	drv, ok := s.reg.Driver(sessionID)
	if !ok || drv == nil {
		return out
	}
	sess := controlSessionOf(drv)
	if sess == nil {
		return out
	}
	entries := sess.Entries(wfdurable.RootConversationID)
	var text strings.Builder
	for _, e := range entries {
		for _, m := range e.Model {
			switch v := m.(type) {
			case message.ItemToolCall:
				if string(v.ID) == toolCallID {
					out.foundCall = true
					out.name = v.Name
					out.args = json.RawMessage(v.Arguments)
				}
			case message.ItemToolResult:
				if string(v.ID) == toolCallID {
					out.foundResult = true
					text.Reset()
					for _, c := range v.Content {
						if c.Text != "" {
							text.WriteString(c.Text)
						}
					}
					out.text = text.String()
				}
			}
		}
	}
	return out
}
