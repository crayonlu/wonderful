// Package app wires transport, EventHub, session runtimes, interactions and
// roster into the wf.server.v1 C/S server (issues 0812–0818).
package app

import (
	"encoding/json"
	"fmt"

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

// MapACPToolKindForPermission is a convenience alias kept near ACP mapping.
func MapACPToolKind(kind string) string {
	switch kind {
	case "fs_write", "fs_edit":
		return "edit"
	case "shell_run":
		return "execute"
	case "net_egress":
		return "fetch"
	default:
		return "other"
	}
}

// sessionUpdateFromEnvelope converts an EventEnvelope into ACP session/update
// params carrying both the standard ACP update and the raw wf.event.v1 JSON
// (under _meta["com.wonderful/event"]) plus seq for replay/since_seq tracking.
func sessionUpdateFromEnvelope(env hub.EventEnvelope) map[string]any {
	var ev struct {
		Type         string          `json:"type"`
		Text         string          `json:"text"`
		ToolID       string          `json:"tool_id"`
		ToolIDLegacy string          `json:"toolId"`
		Name         string          `json:"name"`
		OK           *bool           `json:"ok"`
		Reason       string          `json:"reason"`
		Code         string          `json:"code"`
		Content      json.RawMessage `json:"content"`
	}
	_ = json.Unmarshal(env.Payload, &ev)
	toolID := firstNonEmpty(ev.ToolID, ev.ToolIDLegacy)
	var upd map[string]any
	switch {
	case env.Type == "subagent_update":
		return map[string]any{"sessionId": env.SessionID, "update": env.Payload}
	case env.Replay:
		// Replay payloads produced by replayHistory are already session/update maps.
		return wrapReplayMeta(env)
	case ev.Type == "user_image_chunk" || env.Type == "user_image_chunk":
		upd = map[string]any{"sessionUpdate": "user_message_chunk", "content": ev.Content}
	case env.Type == "tool_content" || ev.Type == "tool_content":
		upd = map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": toolID, "content": ev.Content}
	case ev.Type == "text_delta" || (ev.Type == "" && env.Type == "text_delta"):
		upd = map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": ev.Text}}
	case ev.Type == "tool_started":
		upd = map[string]any{"sessionUpdate": "tool_call", "toolCallId": toolID, "title": ev.Name, "status": "in_progress"}
	case ev.Type == "tool_finished":
		st := "completed"
		if ev.OK != nil && !*ev.OK {
			st = "failed"
		}
		upd = map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": toolID, "status": st}
	default:
		upd = map[string]any{"sessionUpdate": "session_info_update", "_meta": map[string]any{"com.wonderful/type": firstNonEmpty(ev.Type, env.Type)}}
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

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func itoa64(n int64) string { return fmt.Sprintf("%d", n) }
