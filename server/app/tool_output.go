package app

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfdurable"
	"github.com/crayonlu/wonderful/internal/wfrun"
)

const (
	toolResultWait        = 2 * time.Second
	toolResultPollInitial = 5 * time.Millisecond
	toolResultPollMax     = 25 * time.Millisecond
)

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
		Text    string          `json:"text"`
		Output  string          `json:"output"`
		Content json.RawMessage `json:"content"`
	}
	if json.Unmarshal(raw, &obj) == nil {
		if t := firstNonEmpty(obj.Text, obj.Output); t != "" {
			return t
		}
		if len(obj.Content) > 0 && len(obj.Content) < len(raw) {
			if t := rawJSONText(obj.Content); t != "" {
				return t
			}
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
		if inner, _ := c["content"].(map[string]any); inner != nil {
			if t, _ := inner["text"].(string); t != "" {
				return true
			}
		}
		if t, _ := c["text"].(string); t != "" {
			return true
		}
	}
	return false
}

// existingToolContentBlocks normalizes any content items already on a
// tool_call_update so enrichment preserves non-text items (e.g. diff/terminal)
// without duplicating diff blocks.
func existingToolContentBlocks(raw any) ([]any, bool) {
	var blocks []any
	hasDiff := false
	addItem := func(item any) {
		switch v := item.(type) {
		case DiffContent:
			hasDiff = true
		case map[string]any:
			if v["type"] == "diff" {
				hasDiff = true
			}
		}
		blocks = append(blocks, item)
	}
	switch c := raw.(type) {
	case nil:
		return nil, false
	case []map[string]any:
		for _, item := range c {
			addItem(item)
		}
	case []any:
		for _, item := range c {
			addItem(item)
		}
	case []DiffContent:
		for _, d := range c {
			addItem(d)
		}
	case map[string]any:
		addItem(c)
	case json.RawMessage:
		if len(c) == 0 || string(c) == "null" {
			return nil, false
		}
		var arr []any
		if json.Unmarshal(c, &arr) == nil {
			for _, item := range arr {
				addItem(item)
			}
			return blocks, hasDiff
		}
		var obj map[string]any
		if json.Unmarshal(c, &obj) == nil {
			addItem(obj)
		}
	}
	return blocks, hasDiff
}

// prependToolDiffContent prepends ACP diff blocks for write/edit tool calls
// onto a tool_call_update without duplicating existing diff content.
func prependToolDiffContent(upd map[string]any, name string, args json.RawMessage, cwd string) {
	if upd == nil || (name != "write" && name != "edit") {
		return
	}
	existing, hasDiff := existingToolContentBlocks(upd["content"])
	if hasDiff {
		return
	}
	diffs, ok := ToolEventToDiffContent(name, args, cwd)
	if !ok || len(diffs) == 0 {
		return
	}
	content := make([]any, 0, len(diffs)+len(existing))
	for _, d := range diffs {
		content = append(content, d)
	}
	content = append(content, existing...)
	upd["content"] = content
}

// enrichProjectedToolFinished attaches durable tool-result text to a live
// completed/failed tool_call_update when the wf.event.v1 frame omitted it.
// ToolFinished is published before RecordToolResults, so when wait is true
// this polls briefly while the session runtime is actively running and the
// tool call has not been superseded, honoring ctx.Done() immediately.
func (s *Server) enrichProjectedToolFinished(ctx context.Context, sessionID string, params map[string]any, wait bool) {
	if s == nil || params == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	upd, _ := params["update"].(map[string]any)
	if upd == nil || upd["sessionUpdate"] != "tool_call_update" {
		return
	}
	st, _ := upd["status"].(string)
	if st != "completed" && st != "failed" {
		return
	}
	id, _ := upd["toolCallId"].(string)
	if id == "" {
		return
	}
	existing, hasDiff := existingToolContentBlocks(upd["content"])
	if toolUpdateHasText(upd) {
		if !hasDiff {
			if out := s.scanToolOutcome(sessionID, id); out.foundCall {
				prependToolDiffContent(upd, out.name, out.args, s.reg.cwdForSession(sessionID))
			}
		}
		return
	}
	out := s.scanToolOutcome(sessionID, id)
	if wait && out.foundCall && !out.foundResult && !out.superseded && out.running {
		if ctx.Err() != nil {
			return
		}
		deadline := time.Now().Add(toolResultWait)
		step := toolResultPollInitial
		for time.Now().Before(deadline) {
			if rem := time.Until(deadline); rem < step {
				if rem <= 0 {
					break
				}
				step = rem
			}
			timer := time.NewTimer(step)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			out = s.scanToolOutcome(sessionID, id)
			if out.foundResult || !out.foundCall || out.superseded || !out.running {
				break
			}
			if step < toolResultPollMax {
				step *= 2
				if step > toolResultPollMax {
					step = toolResultPollMax
				}
			}
		}
	}
	outText := boundedTail(out.text, replayOutputCap)
	if outText == "" {
		return
	}
	content := make([]any, 0, len(existing)+1)
	content = append(content, existing...)
	for _, block := range toolOutputContent(outText) {
		content = append(content, block)
	}
	upd["content"] = content
	if !hasDiff {
		prependToolDiffContent(upd, out.name, out.args, s.reg.cwdForSession(sessionID))
	}
}

type toolOutcome struct {
	name        string
	args        json.RawMessage
	text        string
	foundCall   bool
	foundResult bool
	superseded  bool
	running     bool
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
	// Sample running state BEFORE reading Entries so a turn that commits
	// RecordToolResults and then transitions to RuntimeIdle is never missed.
	out.running = drv.State() == wfrun.RuntimeRunning
	sess := controlSessionOf(drv)
	if sess == nil {
		return out
	}
	entries := sess.Entries(wfdurable.RootConversationID)
	var text strings.Builder
	callIdx := -1
	for i, e := range entries {
		if e.Kind == wfdurable.KindReset {
			out.foundCall = false
			out.foundResult = false
			out.superseded = false
			out.name = ""
			out.args = nil
			out.text = ""
			callIdx = -1
			continue
		}
		if callIdx >= 0 && i > callIdx && !out.foundResult {
			switch e.Kind {
			case wfdurable.KindAssistant, wfdurable.KindTurnEnd, wfdurable.KindRewind:
				out.superseded = true
			}
		}
		for _, m := range e.Model {
			switch v := m.(type) {
			case message.ItemToolCall:
				if string(v.ID) == toolCallID {
					out.foundCall = true
					out.foundResult = false
					out.superseded = false
					out.name = v.Name
					out.args = json.RawMessage(v.Arguments)
					out.text = ""
					callIdx = i
				}
			case message.ItemToolResult:
				if string(v.ID) == toolCallID {
					out.foundResult = true
					out.superseded = false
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
