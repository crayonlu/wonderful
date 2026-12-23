package wfapproval

import (
	"encoding/json"
	"path/filepath"
	"strings"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// classify maps a tool call onto an Action. Read-only and unrelated tools return
// ok=false, so the approval guard is a no-op for them.
func classify(call wfcore.ToolCall) (wfcore.Action, bool) {
	var args struct {
		Path    string `json:"path"`
		Command string `json:"command"`
		URL     string `json:"url"`
		Query   string `json:"query"`
	}
	if len(call.Args) > 0 {
		_ = json.Unmarshal(call.Args, &args)
	}
	switch call.Name {
	case "write":
		return wfcore.Action{Kind: wfcore.ActionFsWrite, Target: normalizePath(args.Path), ToolName: call.Name, ToolCallID: string(call.ID)}, true
	case "edit":
		return wfcore.Action{Kind: wfcore.ActionFsEdit, Target: normalizePath(args.Path), ToolName: call.Name, ToolCallID: string(call.ID)}, true
	case "run_shell":
		if args.Command == "" {
			return wfcore.Action{}, false
		}
		return wfcore.Action{Kind: wfcore.ActionShellRun, Target: args.Command, ToolName: call.Name, ToolCallID: string(call.ID)}, true
	case "web_fetch":
		if args.URL == "" {
			return wfcore.Action{}, false
		}
		return wfcore.Action{Kind: wfcore.ActionNetEgress, Target: args.URL, ToolName: call.Name, ToolCallID: string(call.ID)}, true
	case "web_search":
		if args.Query == "" {
			return wfcore.Action{}, false
		}
		return wfcore.Action{Kind: wfcore.ActionNetEgress, Target: args.Query, ToolName: call.Name, ToolCallID: string(call.ID)}, true
	}
	if strings.HasPrefix(call.Name, "mcp__") {
		return wfcore.Action{Kind: wfcore.ActionMcpCall, Target: call.Name, ToolName: call.Name, ToolCallID: string(call.ID)}, true
	}
	return wfcore.Action{}, false
}

// normalizePath makes two paths that differ only by "." or a trailing slash
// compare equal, so an allowlist glob is stable.
func normalizePath(p string) string {
	if p == "" {
		return ""
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return filepath.Clean(p)
	}
	return abs
}
