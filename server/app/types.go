// Package app wires transport, EventHub, session runtimes, interactions and
// roster into the wf.server.v1 C/S server (issues 0812–0818).
package app

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/crayonlu/wonderful/server/hub"
	"github.com/crayonlu/wonderful/server/proto"
)

// RPCError builds a JSON-RPC error carrying a WFxxxx business code.
func RPCError(code int, wfcode, op, msg string) *proto.Error {
	if code == 0 {
		code = proto.CodeServerBase
	}
	return &proto.Error{
		Code: code, Message: msg,
		Data: proto.ErrorData{Code: wfcode, Op: op, Msg: msg},
	}
}

// SessionMeta holds user-visible per-session state tracked by the server.
type SessionMeta struct {
	SessionID string
	Title     string
	Cwd       string
	ModelID   string
	Terminal  string // "", "completed", "failed"
}

// SubagentBinding tracks one child subagent session (issue 0815).
type SubagentBinding struct {
	ChildSessionID  string
	ParentSessionID string // direct parent session ID
	Title           string
	Description     string
	State           string // running | requires_action | idle | unknown
	StopReason      string
}

// ToSubagentUpdate renders an ACP sessionUpdate="subagent_update" update object
// (fields per <https://agentclientprotocol.com/protocol/v1/subagents>, retrieved
// 2026-12-27). State/stopReason patches omit fields when unknown so clients
// retain prior state.
func ToSubagentUpdate(b SubagentBinding) map[string]any {
	stateObj := map[string]any{}
	switch b.State {
	case "running", "requires_action":
		stateObj["state"] = b.State
	case "idle":
		stateObj["state"] = "idle"
		if b.StopReason != "" {
			stateObj["stopReason"] = b.StopReason
		}
	case "unknown", "":
		// Omit state per patch semantics.
	default:
		stateObj["state"] = b.State
	}
	inner := map[string]any{
		"state":        stateObj,
		"capabilities": map[string]any{"cancel": true},
	}
	if b.Title != "" {
		inner["title"] = b.Title
	}
	return map[string]any{
		"sessionUpdate": "subagent_update",
		"sessionId":     b.ChildSessionID,
		"state":         stateObj,
		"capabilities":  map[string]any{"cancel": true},
		"_meta": map[string]any{
			"com.wonderful/subagent": map[string]any{
				"childSessionId": b.ChildSessionID, "parentSessionId": b.ParentSessionID,
				"title": b.Title, "state": inner["state"], "capabilities": inner["capabilities"],
			},
		},
	}
}

// MapACPToolKind maps a core tool/action name to an ACP ToolKind
// (<https://agentclientprotocol.com/protocol/v1/tool-calls>, 2026-12-27).
func MapACPToolKind(kind string) string {
	switch kind {
	case "fs_write", "fs_edit", "write", "edit":
		return "edit"
	case "shell_run", "run_shell", "shell", "execute":
		return "execute"
	case "fs_read", "read", "read_file", "cat":
		return "read"
	case "list_dir", "list", "ls", "glob", "grep", "search", "find", "filename_search":
		return "search"
	case "net_egress", "fetch", "web_fetch":
		return "fetch"
	case "think", "thinking":
		return "think"
	default:
		return "other"
	}
}

// eventEnvelopeData is the decoded wf.event.v1 payload used by live projection.
type eventEnvelopeData struct {
	Type         string          `json:"type"`
	Text         string          `json:"text"`
	Summary      string          `json:"summary"`
	Message      string          `json:"message"`
	ToolID       string          `json:"tool_id"`
	ToolIDLegacy string          `json:"toolId"`
	Name         string          `json:"name"`
	OK           *bool           `json:"ok"`
	Reason       string          `json:"reason"`
	Code         string          `json:"code"`
	Content      json.RawMessage `json:"content"`
	RawInput     json.RawMessage `json:"rawInput"`
	Payload      json.RawMessage `json:"payload"`
}

// sessionUpdateFromEnvelope converts an EventEnvelope into ACP session/update
// params carrying both the standard ACP update and the raw wf.event.v1 JSON
// (under _meta["com.wonderful/event"]) plus seq for replay/since_seq tracking.
func sessionUpdateFromEnvelope(env hub.EventEnvelope) map[string]any {
	var ev eventEnvelopeData
	_ = json.Unmarshal(env.Payload, &ev)
	toolID := firstNonEmpty(ev.ToolID, ev.ToolIDLegacy)
	kind := firstNonEmpty(ev.Type, env.Type)
	var upd map[string]any
	switch {
	case env.Type == "subagent_update":
		return map[string]any{"sessionId": env.SessionID, "update": env.Payload}
	case env.Replay:
		// Replay payloads produced by replayHistory are already session/update maps.
		return wrapReplayMeta(env)
	case kind == "user_image_chunk" || kind == "user_text_chunk" || kind == "user_message_chunk":
		// Harness-injected user chunks must never appear as user turns (0848).
		if isSyntheticUserEnvelope(env, ev) {
			return nil
		}
		if kind == "user_image_chunk" {
			upd = map[string]any{"sessionUpdate": "user_message_chunk", "content": ev.Content}
		} else {
			text := firstNonEmpty(ev.Text, eventContentText(ev.Content), payloadText(ev.Payload))
			if text == "" {
				return nil
			}
			upd = map[string]any{"sessionUpdate": "user_message_chunk", "content": map[string]any{"type": "text", "text": text}}
		}
	case kind == "tool_content":
		upd = map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": toolID, "content": ev.Content}
	case kind == "thinking_delta" || kind == "agent_thought_chunk":
		upd = map[string]any{
			"sessionUpdate": "agent_thought_chunk",
			"content":       map[string]any{"type": "text", "text": firstNonEmpty(ev.Text, payloadText(ev.Payload))},
		}
	case kind == "tool_progress" || kind == "tool_progressed":
		chunk := firstNonEmpty(payloadText(ev.Payload), ev.Text)
		upd = map[string]any{
			"sessionUpdate": "tool_call_update",
			"toolCallId":    toolID,
			"content":       []map[string]any{{"type": "content", "content": map[string]any{"type": "text", "text": chunk}}},
			"_meta":         map[string]any{"com.wonderful/append": true},
		}
	case kind == "tool_started":
		upd = map[string]any{
			"sessionUpdate": "tool_call",
			"toolCallId":    toolID,
			"title":         ev.Name,
			"kind":          MapACPToolKind(ev.Name),
			"status":        "in_progress",
		}
		if raw := toolRawInput(ev); len(raw) > 0 {
			upd["rawInput"] = raw
		}
	case kind == "tool_finished":
		st := "completed"
		if ev.OK != nil && !*ev.OK {
			st = "failed"
		}
		upd = map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": toolID, "status": st}
		if outText := boundedTail(toolFinishedOutputText(ev), replayOutputCap); outText != "" {
			upd["content"] = toolOutputContent(outText)
		} else if len(ev.Content) > 0 && string(ev.Content) != "null" {
			upd["content"] = ev.Content
		}
	case kind == "compaction_applied" || kind == "compaction":
		upd = map[string]any{
			"sessionUpdate": "compaction",
			"summary":       firstNonEmpty(ev.Summary, ev.Text, payloadText(ev.Payload)),
			"_meta":         map[string]any{"com.wonderful/type": "compaction"},
		}
	case kind == "error":
		upd = map[string]any{
			"sessionUpdate": "error",
			"code":          ev.Code,
			"message":       firstNonEmpty(ev.Message, ev.Text, ev.Reason, ev.Code),
		}
	case kind == "text_delta":
		upd = map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": ev.Text}}
	default:
		upd = map[string]any{"sessionUpdate": "session_info_update", "_meta": map[string]any{"com.wonderful/type": kind}}
	}
	return map[string]any{
		"sessionId": env.SessionID,
		"update":    upd,
		"_meta": map[string]any{
			"com.wonderful/seq":   env.HubSeq,
			"com.wonderful/event": env.Payload,
		},
	}
}

// isSyntheticUserEnvelope reports whether a live user chunk carries harness
// context (runtime-context, system-reminder, synthetic reason) rather than the
// user's own words (0848).
func isSyntheticUserEnvelope(env hub.EventEnvelope, ev eventEnvelopeData) bool {
	var meta struct {
		SyntheticReason string `json:"synthetic_reason"`
		Meta            struct {
			SyntheticReason string `json:"com.wonderful/synthetic_reason"`
		} `json:"_meta"`
	}
	if json.Unmarshal(env.Payload, &meta) == nil &&
		(meta.SyntheticReason != "" || meta.Meta.SyntheticReason != "") {
		return true
	}
	for _, text := range []string{ev.Text, ev.Message, payloadText(ev.Payload), eventContentText(ev.Content)} {
		if looksLikeSyntheticUserText(text) {
			return true
		}
	}
	return false
}

func looksLikeSyntheticUserText(s string) bool {
	return strings.Contains(s, "<runtime-context>") || strings.Contains(s, "<system-reminder>")
}

// eventContentText extracts text from a single ACP content block.
func eventContentText(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var c struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &c) == nil {
		return c.Text
	}
	return ""
}

// payloadText extracts a string payload emitted by wfcore.ReportToolProgress
// ({"text": ...}) or a plain JSON string payload.
func payloadText(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var obj struct {
		Text   string `json:"text"`
		Output string `json:"output"`
	}
	if json.Unmarshal(raw, &obj) == nil {
		return firstNonEmpty(obj.Text, obj.Output)
	}
	return ""
}

func toolRawInput(ev eventEnvelopeData) json.RawMessage {
	if len(ev.RawInput) > 0 && string(ev.RawInput) != "null" {
		return ev.RawInput
	}
	var obj struct {
		RawInput json.RawMessage `json:"rawInput"`
		Snake    json.RawMessage `json:"raw_input"`
	}
	if json.Unmarshal(ev.Payload, &obj) == nil {
		if len(obj.RawInput) > 0 && string(obj.RawInput) != "null" {
			return obj.RawInput
		}
		if len(obj.Snake) > 0 && string(obj.Snake) != "null" {
			return obj.Snake
		}
	}
	return nil
}

func wrapReplayMeta(env hub.EventEnvelope) map[string]any {
	var m map[string]any
	if json.Unmarshal(env.Payload, &m) == nil && m["update"] != nil {
		m["sessionId"] = env.SessionID
		meta, _ := m["_meta"].(map[string]any)
		if meta == nil {
			meta = map[string]any{}
		}
		meta["com.wonderful/isReplay"] = true
		meta["com.wonderful/seq"] = env.HubSeq
		m["_meta"] = meta
		return m
	}
	return map[string]any{
		"sessionId": env.SessionID,
		"update":    map[string]any{"sessionUpdate": "session_info_update", "_meta": map[string]any{"com.wonderful/replay": true}},
		"_meta":     map[string]any{"com.wonderful/isReplay": true, "com.wonderful/seq": env.Seq},
	}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func itoa64(n int64) string { return fmt.Sprintf("%d", n) }
