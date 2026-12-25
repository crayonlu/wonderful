// Package wfwirecheck holds pure protocol invariant checkers for raw wire
// captures (OpenAI chat-completions HTTP JSON, SSE streams, NDJSON event
// streams, MCP JSON-RPC frames) and secret-leak checks.
//
// The checkers perform no I/O and never modify their input; they are used both
// by live strict gateways (to reject malformed requests with HTTP 400) and by
// post-run auditors inspecting recorded traffic.
package wfwirecheck

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// OpenAIRequestIssues validates one OpenAI chat-completions request body.
// Empty result means the message sequence is legal on a strict gateway.
func OpenAIRequestIssues(body []byte) []string {
	var req struct {
		Messages []map[string]any `json:"messages"`
		Tools    []map[string]any `json:"tools"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		return []string{"body is not JSON: " + err.Error()}
	}
	if req.Messages == nil {
		return []string{"request has no messages field"}
	}
	var issues []string
	if len(req.Tools) == 0 {
		// tools is optional on chat completions; check shape when present.
	} else {
		for i, t := range req.Tools {
			fn, ok := t["function"].(map[string]any)
			if t["type"] != "function" || !ok {
				issues = append(issues, fmt.Sprintf("tools[%d] is not a function tool", i))
				continue
			}
			if name, _ := fn["name"].(string); name == "" {
				issues = append(issues, fmt.Sprintf("tools[%d] has empty function name", i))
			}
			params, ok := fn["parameters"].(map[string]any)
			if !ok || params["type"] != "object" {
				issues = append(issues, fmt.Sprintf("tools[%d] parameters is not a JSON schema object", i))
			}
		}
	}

	for i, m := range req.Messages {
		role, _ := m["role"].(string)
		switch role {
		case "system":
			if i != 0 {
				issues = append(issues, fmt.Sprintf("messages[%d]: mid-conversation system message", i))
			}
		case "developer", "user":
			if emptyContent(m["content"]) {
				issues = append(issues, fmt.Sprintf("messages[%d]: %s has empty content", i, role))
			}
		case "assistant":
			tcs := m["tool_calls"]
			if tcs == nil {
				if emptyContent(m["content"]) {
					issues = append(issues, fmt.Sprintf("messages[%d]: assistant has neither content nor tool_calls", i))
					continue
				}
				continue
			}
			arr, ok := tcs.([]any)
			if !ok || len(arr) == 0 {
				issues = append(issues, fmt.Sprintf("messages[%d]: assistant tool_calls must be a non-empty array", i))
				continue
			}
			seen := map[string]bool{}
			for j, tc := range arr {
				tm, ok := tc.(map[string]any)
				if !ok {
					issues = append(issues, fmt.Sprintf("messages[%d].tool_calls[%d] not an object", i, j))
					continue
				}
				id, _ := tm["id"].(string)
				if id == "" {
					issues = append(issues, fmt.Sprintf("messages[%d].tool_calls[%d] empty id", i, j))
				} else if seen[id] {
					issues = append(issues, fmt.Sprintf("messages[%d] duplicate tool_call id %s", i, id))
				}
				seen[id] = true
				fn, ok := tm["function"].(map[string]any)
				if !ok {
					issues = append(issues, fmt.Sprintf("messages[%d].tool_calls[%d] missing function", i, j))
					continue
				}
				name, _ := fn["name"].(string)
				args, _ := fn["arguments"].(string)
				if name == "" || args == "" || !json.Valid([]byte(args)) {
					issues = append(issues, fmt.Sprintf("messages[%d] tool_call %s has empty name or invalid JSON arguments %q", i, id, args))
				}
			}
			// Contiguous tool result block: must follow immediately and cover every call once.
			got := map[string]int{}
			j := i + 1
			for ; j < len(req.Messages); j++ {
				rm := req.Messages[j]
				if rm["role"] != "tool" {
					break
				}
				id, _ := rm["tool_call_id"].(string)
				got[id]++
				if emptyContent(rm["content"]) {
					issues = append(issues, fmt.Sprintf("messages[%d]: tool result %s has empty content", j, id))
				}
			}
			for id := range seen {
				if got[id] != 1 {
					issues = append(issues, fmt.Sprintf("messages[%d] tool_call %s answered %d times (want 1)", i, id, got[id]))
				}
			}
			for id := range got {
				if !seen[id] {
					issues = append(issues, fmt.Sprintf("orphan tool result %s at messages[%d..%d]", id, i+1, j-1))
				}
			}
		case "tool":
			// Only valid inside a preceding assistant's tool result block, which was
			// already verified by that assistant's loop. Reject if preceded by non-tool/non-assistant.
			if i == 0 || (req.Messages[i-1]["role"] != "assistant" && req.Messages[i-1]["role"] != "tool") {
				issues = append(issues, fmt.Sprintf("messages[%d]: unexpected tool message without preceding assistant tool_calls", i))
			} else if req.Messages[i-1]["role"] == "assistant" {
				if _, ok := req.Messages[i-1]["tool_calls"]; !ok {
					issues = append(issues, fmt.Sprintf("messages[%d]: tool message follows assistant without tool_calls", i))
				}
			}
		default:
			issues = append(issues, fmt.Sprintf("messages[%d]: unknown role %q", i, role))
		}
	}
	sort.Strings(issues)
	return issues
}

func emptyContent(c any) bool {
	if c == nil {
		return true
	}
	switch v := c.(type) {
	case string:
		return strings.TrimSpace(v) == ""
	case []any:
		return len(v) == 0
	case json.RawMessage:
		s := strings.TrimSpace(string(v))
		return s == "" || s == "null" || s == `""` || s == "[]"
	default:
		return false
	}
}

// SSESummary summarizes a raw text/event-stream capture.
type SSESummary struct {
	Events      int      `json:"events"`
	HasDone     bool     `json:"has_done"`
	FinishTypes []string `json:"finish_types,omitempty"`
	HasUsage    bool     `json:"has_usage"`
}

// SSEIssues checks OpenAI-style SSE framing: data lines carry JSON payloads
// and the stream ends with data: [DONE].
func SSEIssues(raw []byte) (SSESummary, []string) {
	var sum SSESummary
	var issues []string
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return sum, []string{"empty SSE stream"}
	}
	for _, ev := range strings.Split(text, "\n\n") {
		ev = strings.TrimSpace(ev)
		if ev == "" {
			continue
		}
		var payload strings.Builder
		for _, line := range strings.Split(ev, "\n") {
			if strings.HasPrefix(line, "data:") {
				p := strings.TrimPrefix(line, "data:")
				p = strings.TrimPrefix(p, " ")
				payload.WriteString(p)
			}
		}
		p := strings.TrimSpace(payload.String())
		if p == "" {
			continue // comment-only keepalive event
		}
		sum.Events++
		if p == "[DONE]" {
			sum.HasDone = true
			continue
		}
		if !json.Valid([]byte(p)) {
			issues = append(issues, "SSE data event is not valid JSON: "+p[:min(80, len(p))])
			continue
		}
		var obj map[string]any
		_ = json.Unmarshal([]byte(p), &obj)
		if obj["usage"] != nil {
			sum.HasUsage = true
		}
		if ch, ok := obj["choices"].([]any); ok {
			for _, c := range ch {
				cm, ok := c.(map[string]any)
				if !ok {
					continue
				}
				if fr, ok := cm["finish_reason"].(string); ok && fr != "" {
					sum.FinishTypes = append(sum.FinishTypes, fr)
				}
			}
		}
	}
	if !sum.HasDone {
		issues = append(issues, "SSE stream did not terminate with data: [DONE]")
	}
	return sum, issues
}

// NDJSONIssues checks a newline-delimited JSON stream and returns parsed
// objects plus any per-line issues. seq, when non-nil, checks a monotonic
// counter starting at 0 on messages carrying a numeric "seq".
func NDJSONIssues(raw []byte, checkSeq bool) ([]map[string]any, []string) {
	var out []map[string]any
	var issues []string
	lines := bytes.Split(bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n")), []byte("\n"))
	nextSeq := 0
	for i, ln := range lines {
		s := strings.TrimSpace(string(ln))
		if s == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(s), &m); err != nil {
			issues = append(issues, fmt.Sprintf("line %d is not a JSON object", i+1))
			continue
		}
		out = append(out, m)
		if checkSeq {
			v, ok := m["seq"].(float64)
			if !ok || int(v) != nextSeq {
				issues = append(issues, fmt.Sprintf("line %d seq mismatch (want %d)", i+1, nextSeq))
			}
			nextSeq++
		}
	}
	return out, issues
}

// JSONRPCLineIssues validates one NDJSON JSON-RPC frame line.
func JSONRPCLineIssues(line []byte) []string {
	var m map[string]any
	if err := json.Unmarshal(line, &m); err != nil {
		return []string{"frame is not valid JSON"}
	}
	if m["jsonrpc"] != "2.0" {
		return []string{"frame lacks jsonrpc:2.0"}
	}
	if method, ok := m["method"].(string); ok && method != "" {
		return nil
	}
	_, hasResult := m["result"]
	_, hasErr := m["error"]
	if hasResult == hasErr {
		return []string{"response has neither result nor exactly one of result/error"}
	}
	if _, hasID := m["id"]; !hasID {
		return []string{"response lacks id"}
	}
	return nil
}

// SecretHits returns which non-trivial secret strings appear in blob.
func SecretHits(name string, blob []byte, secrets []string) []string {
	var hits []string
	for _, s := range secrets {
		if len(s) < 6 {
			continue
		}
		if bytes.Contains(blob, []byte(s)) {
			hits = append(hits, name)
		}
	}
	return hits
}
