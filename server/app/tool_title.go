package app

import (
	"context"
	"encoding/json"
	"strings"
	"unicode/utf8"
)

const toolTitleMaxRunes = 80

// ToolCallTitle builds a human-readable ACP tool_call title from the tool name
// and its JSON arguments. File tools prefer the path; shell tools prefer the
// command summary. The result is never empty and never an opaque call id.
func ToolCallTitle(name string, raw json.RawMessage) string {
	name = strings.TrimSpace(name)
	args := decodeToolArgs(raw)
	summary := toolArgSummary(name, args)
	switch {
	case summary != "" && isPathTool(name):
		return clipTitle(summary)
	case summary != "" && isShellTool(name):
		return clipTitle(summary)
	case summary != "" && name != "":
		return clipTitle(name + " " + summary)
	case summary != "":
		return clipTitle(summary)
	case name != "":
		return name
	default:
		return "tool"
	}
}

func decodeToolArgs(raw json.RawMessage) map[string]any {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var args map[string]any
	if json.Unmarshal(raw, &args) == nil {
		return args
	}
	var encoded string
	if json.Unmarshal(raw, &encoded) == nil && encoded != "" {
		_ = json.Unmarshal([]byte(encoded), &args)
	}
	return args
}

func toolArgSummary(name string, args map[string]any) string {
	if len(args) == 0 {
		return ""
	}
	switch {
	case isPathTool(name):
		return firstArgString(args, "path", "file", "file_path", "filePath", "target")
	case isShellTool(name):
		return firstLine(firstArgString(args, "command", "cmd", "script"))
	case name == "grep":
		pattern := firstArgString(args, "pattern", "query")
		path := firstArgString(args, "path")
		return joinSummary(pattern, path)
	case name == "glob":
		return firstArgString(args, "pattern", "glob", "path")
	case name == "list" || name == "ls":
		return firstArgString(args, "path")
	default:
		return firstArgString(args, "path", "command", "pattern", "query", "url", "uri", "name", "id")
	}
}

func isPathTool(name string) bool {
	switch name {
	case "read", "write", "edit", "fs_read", "fs_write", "fs_edit":
		return true
	default:
		return false
	}
}

func isShellTool(name string) bool {
	switch name {
	case "run_shell", "shell_run", "shell", "execute":
		return true
	default:
		return false
	}
}

func firstArgString(args map[string]any, keys ...string) string {
	for _, key := range keys {
		if s, ok := args[key].(string); ok {
			if trimmed := strings.TrimSpace(s); trimmed != "" {
				return trimmed
			}
		}
	}
	return ""
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		s = strings.TrimSpace(s[:i])
	}
	return s
}

func joinSummary(parts ...string) string {
	var out []string
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, " ")
}

func clipTitle(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= toolTitleMaxRunes {
		return s
	}
	runes := []rune(s)
	return string(runes[:toolTitleMaxRunes-1]) + "…"
}

// enrichProjectedSessionUpdate fills live tool_call titles/args and attaches
// tool result text onto completed tool_call_update frames. When wait is true,
// live streaming may briefly poll for durable tool results while honoring ctx.
// Replay/catch-up callers pass wait=false so they never block.
func (s *Server) enrichProjectedSessionUpdate(ctx context.Context, sessionID string, params map[string]any, wait bool) {
	s.enrichProjectedToolCall(sessionID, params)
	s.enrichProjectedToolFinished(ctx, sessionID, params, wait)
}

// enrichProjectedToolCall fills rawInput from the durable log when the live
// tool_started event omitted arguments, then replaces a bare tool name with a
// human-readable title (path or command summary).
func (s *Server) enrichProjectedToolCall(sessionID string, params map[string]any) {
	if s == nil || params == nil {
		return
	}
	upd, _ := params["update"].(map[string]any)
	if upd == nil || upd["sessionUpdate"] != "tool_call" {
		return
	}
	name, _ := upd["title"].(string)
	raw := rawInputBytes(upd["rawInput"])
	if len(raw) == 0 {
		if id, _ := upd["toolCallId"].(string); id != "" {
			raw = s.toolCallArgs(sessionID, id)
			if len(raw) > 0 {
				upd["rawInput"] = json.RawMessage(raw)
			}
		}
	}
	upd["title"] = ToolCallTitle(name, raw)
}

func rawInputBytes(v any) json.RawMessage {
	switch x := v.(type) {
	case nil:
		return nil
	case json.RawMessage:
		if len(x) == 0 || string(x) == "null" {
			return nil
		}
		return x
	case []byte:
		if len(x) == 0 || string(x) == "null" {
			return nil
		}
		return json.RawMessage(x)
	case string:
		if strings.TrimSpace(x) == "" {
			return nil
		}
		return json.RawMessage(x)
	default:
		b, err := json.Marshal(x)
		if err != nil || string(b) == "null" {
			return nil
		}
		return b
	}
}
