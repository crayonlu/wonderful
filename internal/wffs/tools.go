package wffs

import (
	"context"
	"encoding/json"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

const readSchema = `{
  "type":"object",
  "properties":{"path":{"type":"string"},"offset":{"type":"integer","minimum":1},"limit":{"type":"integer","minimum":1}},
  "required":["path"],"additionalProperties":false
}`

const writeSchema = `{
  "type":"object",
  "properties":{"path":{"type":"string"},"content":{"type":"string"}},
  "required":["path","content"],"additionalProperties":false
}`

const editSchema = `{
  "type":"object",
  "properties":{
    "path":{"type":"string"},
    "oldText":{"type":"string"},
    "newText":{"type":"string"},
    "edits":{"type":"array","items":{"type":"object","properties":{"oldText":{"type":"string"},"newText":{"type":"string"},"replaceAll":{"type":"boolean"}},"required":["oldText","newText"]}}
  },
  "required":["path"],"additionalProperties":false
}`

// ReadTool is the model-facing `read` tool.
type ReadTool struct{ S *Service }

func (t ReadTool) Schema() json.RawMessage { return json.RawMessage(readSchema) }
func (ReadTool) ParallelSafety(json.RawMessage) wfcore.ParallelSafety {
	return wfcore.ParallelSafe
}
func (ReadTool) RequiresCapability() wfcore.CapabilityMask { return wfcore.CapFSRead }
func (ReadTool) IsReadOnly() bool                          { return true }
func (ReadTool) RequiresUserInteraction() bool             { return false }
func (t ReadTool) Invoke(ctx context.Context, args json.RawMessage) (*wfcore.ToolResult, error) {
	var req struct {
		Path   string `json:"path"`
		Offset int    `json:"offset"`
		Limit  int    `json:"limit"`
	}
	if err := json.Unmarshal(args, &req); err != nil {
		return errResult(wfcore.WF3001, err.Error()), nil
	}
	out, err := t.S.Read(ctx, ReadReq{Path: req.Path, Offset: req.Offset, Limit: req.Limit})
	if err != nil {
		return errResult(wfcore.CodeOf(err), err.Error()), nil
	}
	return &wfcore.ToolResult{Content: out.Content}, nil
}

// WriteTool is the model-facing `write` tool.
type WriteTool struct{ S *Service }

func (t WriteTool) Schema() json.RawMessage { return json.RawMessage(writeSchema) }
func (WriteTool) ParallelSafety(json.RawMessage) wfcore.ParallelSafety {
	return wfcore.ParallelUnsafe
}
func (WriteTool) RequiresCapability() wfcore.CapabilityMask { return wfcore.CapFSWrite }
func (WriteTool) IsReadOnly() bool                          { return false }
func (WriteTool) RequiresUserInteraction() bool             { return false }
func (t WriteTool) Invoke(ctx context.Context, args json.RawMessage) (*wfcore.ToolResult, error) {
	var req struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if err := json.Unmarshal(args, &req); err != nil {
		return errResult(wfcore.WF3001, err.Error()), nil
	}
	out, err := t.S.Write(ctx, WriteReq{Path: req.Path, Content: []byte(req.Content)})
	if err != nil {
		return errResult(wfcore.CodeOf(err), err.Error()), nil
	}
	return &wfcore.ToolResult{Content: "wrote " + req.Path + " (" + itoa(out.Bytes) + " bytes)"}, nil
}

// EditTool is the model-facing `edit` tool.
type EditTool struct{ S *Service }

func (t EditTool) Schema() json.RawMessage { return json.RawMessage(editSchema) }
func (EditTool) ParallelSafety(json.RawMessage) wfcore.ParallelSafety {
	return wfcore.ParallelUnsafe
}
func (EditTool) RequiresCapability() wfcore.CapabilityMask { return wfcore.CapFSWrite }
func (EditTool) IsReadOnly() bool                          { return false }
func (EditTool) RequiresUserInteraction() bool             { return false }
func (t EditTool) Invoke(ctx context.Context, args json.RawMessage) (*wfcore.ToolResult, error) {
	var req struct {
		Path    string `json:"path"`
		OldText string `json:"oldText"`
		NewText string `json:"newText"`
		Edits   []Edit `json:"edits"`
	}
	if err := json.Unmarshal(args, &req); err != nil {
		return errResult(wfcore.WF3001, err.Error()), nil
	}
	out, err := t.S.Edit(ctx, EditReq{Path: req.Path, Edits: req.Edits, OldText: req.OldText, NewText: req.NewText})
	if err != nil {
		return errResult(wfcore.CodeOf(err), err.Error()), nil
	}
	return &wfcore.ToolResult{Content: "applied " + itoa(out.Applied) + " edit(s)"}, nil
}

func errResult(code wfcore.WFCode, msg string) *wfcore.ToolResult {
	if code == "" {
		code = wfcore.WF3004
	}
	return &wfcore.ToolResult{Content: string(code) + ": " + msg, IsError: true}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

func (ReadTool) Description() string {
	return "Read a text file from the workspace. Input: path (relative or absolute), optional offset/limit."
}

func (WriteTool) Description() string {
	return "Write (create or overwrite) a file in the workspace. Input: path, content."
}

func (EditTool) Description() string {
	return "Replace an exact string in a file. Input: path, old_string, new_string."
}
