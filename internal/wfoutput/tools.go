package wfoutput

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

const recallSchema = `{
  "type":"object",
  "properties":{
    "token":{"type":"string","pattern":"^[0-9a-f]{16}$","description":"Spill token printed in a truncated tool result."},
    "offset":{"type":"integer","minimum":0,"description":"Byte offset into the spilled output."},
    "limit":{"type":"integer","minimum":1,"description":"Maximum bytes to return."},
    "grep":{"type":"string","description":"Return only lines matching this RE2 pattern."},
    "ignore_case":{"type":"boolean"},
    "max_matches":{"type":"integer","minimum":1}
  },
  "required":["token"],"additionalProperties":false
}`

// RecallTool is the model-facing recall tool.
type RecallTool struct{ S *Service }

func (RecallTool) Schema() json.RawMessage { return json.RawMessage(recallSchema) }
func (RecallTool) ParallelSafety(json.RawMessage) wfcore.ParallelSafety {
	return wfcore.ParallelSafe
}
func (RecallTool) RequiresCapability() wfcore.CapabilityMask { return wfcore.CapFSRead }
func (RecallTool) IsReadOnly() bool                          { return true }
func (RecallTool) RequiresUserInteraction() bool             { return false }

func (t RecallTool) Invoke(ctx context.Context, args json.RawMessage) (*wfcore.ToolResult, error) {
	var req RecallReq
	if err := json.Unmarshal(args, &req); err != nil {
		return &wfcore.ToolResult{Content: fmt.Sprintf("%s: %v", wfcore.WF3001, err), IsError: true}, nil
	}
	text, err := t.S.Recall(ctx, req)
	if err != nil {
		return &wfcore.ToolResult{Content: err.Error(), IsError: true}, nil
	}
	return &wfcore.ToolResult{Content: text}, nil
}

func (RecallTool) Description() string {
	return "Recall a previously spilled large tool output by token."
}
