package wfsearch

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

const grepSchema = `{
  "type":"object",
  "properties":{
    "pattern":{"type":"string"},"path":{"type":"string"},"glob":{"type":"string"},
    "case_insensitive":{"type":"boolean"},"literal":{"type":"boolean"},"multiline":{"type":"boolean"},
    "before":{"type":"integer","minimum":0},"after":{"type":"integer","minimum":0},"context":{"type":"integer","minimum":0},
    "output_mode":{"type":"string","enum":["content","files_with_matches","count"]},
    "head_limit":{"type":"integer","minimum":1}
  },
  "required":["pattern"],"additionalProperties":false
}`
const globSchema = `{"type":"object","properties":{"pattern":{"type":"string"},"path":{"type":"string"},"limit":{"type":"integer","minimum":1}},"required":["pattern"],"additionalProperties":false}`
const listSchema = `{"type":"object","properties":{"path":{"type":"string"},"limit":{"type":"integer","minimum":1}},"additionalProperties":false}`
const fuzzySchema = `{"type":"object","properties":{"query":{"type":"string"},"limit":{"type":"integer","minimum":1}},"required":["query"],"additionalProperties":false}`

// GrepTool is the model-facing `grep` tool.
type GrepTool struct{ S *Service }

func (t GrepTool) Schema() json.RawMessage { return json.RawMessage(grepSchema) }
func (GrepTool) ParallelSafety(json.RawMessage) wfcore.ParallelSafety {
	return wfcore.ParallelSafe
}
func (GrepTool) RequiresCapability() wfcore.CapabilityMask { return wfcore.CapFSRead }
func (GrepTool) IsReadOnly() bool                          { return true }
func (GrepTool) RequiresUserInteraction() bool             { return false }
func (t GrepTool) Invoke(ctx context.Context, args json.RawMessage) (*wfcore.ToolResult, error) {
	var req GrepReq
	if err := json.Unmarshal(args, &req); err != nil {
		return searchResult(wfcore.WF3001, err.Error()), nil
	}
	out, err := t.S.Grep(ctx, req)
	if err != nil {
		return searchResult(wfcore.CodeOf(err), err.Error()), nil
	}
	return &wfcore.ToolResult{Content: out.Text}, nil
}

// GlobTool is the model-facing `glob` tool.
type GlobTool struct{ S *Service }

func (t GlobTool) Schema() json.RawMessage { return json.RawMessage(globSchema) }
func (GlobTool) ParallelSafety(json.RawMessage) wfcore.ParallelSafety {
	return wfcore.ParallelSafe
}
func (GlobTool) RequiresCapability() wfcore.CapabilityMask { return wfcore.CapFSRead }
func (GlobTool) IsReadOnly() bool                          { return true }
func (GlobTool) RequiresUserInteraction() bool             { return false }
func (t GlobTool) Invoke(ctx context.Context, args json.RawMessage) (*wfcore.ToolResult, error) {
	var req GlobReq
	if err := json.Unmarshal(args, &req); err != nil {
		return searchResult(wfcore.WF3001, err.Error()), nil
	}
	out, err := t.S.Glob(ctx, req)
	if err != nil {
		return searchResult(wfcore.CodeOf(err), err.Error()), nil
	}
	return &wfcore.ToolResult{Content: out.Text}, nil
}

// ListDirTool is the model-facing `list_dir` tool.
type ListDirTool struct{ S *Service }

func (t ListDirTool) Schema() json.RawMessage { return json.RawMessage(listSchema) }
func (ListDirTool) ParallelSafety(json.RawMessage) wfcore.ParallelSafety {
	return wfcore.ParallelSafe
}
func (ListDirTool) RequiresCapability() wfcore.CapabilityMask { return wfcore.CapFSRead }
func (ListDirTool) IsReadOnly() bool                          { return true }
func (ListDirTool) RequiresUserInteraction() bool             { return false }
func (t ListDirTool) Invoke(ctx context.Context, args json.RawMessage) (*wfcore.ToolResult, error) {
	var req ListDirReq
	if err := json.Unmarshal(args, &req); err != nil {
		return searchResult(wfcore.WF3001, err.Error()), nil
	}
	out, err := t.S.ListDir(ctx, req)
	if err != nil {
		return searchResult(wfcore.CodeOf(err), err.Error()), nil
	}
	return &wfcore.ToolResult{Content: out.Text}, nil
}

// FilenameSearchTool is the model-facing `filename_search` tool.
type FilenameSearchTool struct{ S *Service }

func (t FilenameSearchTool) Schema() json.RawMessage { return json.RawMessage(fuzzySchema) }
func (FilenameSearchTool) ParallelSafety(json.RawMessage) wfcore.ParallelSafety {
	return wfcore.ParallelSafe
}
func (FilenameSearchTool) RequiresCapability() wfcore.CapabilityMask { return wfcore.CapFSRead }
func (FilenameSearchTool) IsReadOnly() bool                          { return true }
func (FilenameSearchTool) RequiresUserInteraction() bool             { return false }
func (t FilenameSearchTool) Invoke(ctx context.Context, args json.RawMessage) (*wfcore.ToolResult, error) {
	var req struct {
		Query string `json:"query"`
		Limit int    `json:"limit"`
	}
	if err := json.Unmarshal(args, &req); err != nil {
		return searchResult(wfcore.WF3001, err.Error()), nil
	}
	paths, degraded, err := t.S.FilenameSearch(ctx, req.Query, req.Limit)
	if err != nil {
		return searchResult(wfcore.CodeOf(err), err.Error()), nil
	}
	prefix := ""
	if degraded {
		prefix = "(fuzzy backend degraded to browse)\n"
	}
	return &wfcore.ToolResult{Content: prefix + strings.Join(paths, "\n") + "\n"}, nil
}

func searchResult(code wfcore.WFCode, msg string) *wfcore.ToolResult {
	if code == "" {
		code = wfcore.WF3401
	}
	return &wfcore.ToolResult{Content: fmt.Sprintf("%s: %s", code, msg), IsError: true}
}

func (GrepTool) Description() string { return "Search file contents by regex." }

func (GlobTool) Description() string { return "List workspace files matching a glob pattern." }

func (ListDirTool) Description() string { return "List the entries of a directory." }

func (FilenameSearchTool) Description() string { return "Find files by name pattern." }
