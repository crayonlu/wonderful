package wfask

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

const askSchema = `{
  "type":"object",
  "properties":{
    "intent":{"type":"string"},
    "questions":{"type":"array","minItems":1,"maxItems":4,"items":{"type":"object","properties":{"id":{"type":"string"},"header":{"type":"string"},"question":{"type":"string"},"options":{"type":"array","items":{"type":"object","properties":{"label":{"type":"string"},"description":{"type":"string"}},"required":["label"]}},"multi_select":{"type":"boolean"},"allow_custom":{"type":"boolean"},"default_label":{"type":"string"}},"required":["id","question"]}}
  },
  "required":["questions"],"additionalProperties":false
}`

// AskTool is the model-facing `ask_user` tool.
type AskTool struct{ S *Service }

func (t AskTool) Schema() json.RawMessage { return json.RawMessage(askSchema) }
func (AskTool) ParallelSafety(json.RawMessage) wfcore.ParallelSafety {
	return wfcore.ParallelUnsafe
}
func (AskTool) RequiresCapability() wfcore.CapabilityMask { return 0 }
func (AskTool) IsReadOnly() bool                          { return true }
func (AskTool) RequiresUserInteraction() bool             { return true }
func (t AskTool) Invoke(ctx context.Context, args json.RawMessage) (*wfcore.ToolResult, error) {
	var req struct {
		Intent    string     `json:"intent"`
		Questions []Question `json:"questions"`
	}
	if err := json.Unmarshal(args, &req); err != nil {
		return askResult(wfcore.WF3001, err.Error()), nil
	}
	out, err := t.S.Ask(ctx, req.Questions, req.Intent)
	if err != nil {
		return askResult(wfcore.CodeOf(err), err.Error()), nil
	}
	return &wfcore.ToolResult{Content: string(Marshal(out))}, nil
}

func askResult(code wfcore.WFCode, msg string) *wfcore.ToolResult {
	if code == "" {
		code = wfcore.WF3702
	}
	return &wfcore.ToolResult{Content: fmt.Sprintf("%s: %s", code, msg), IsError: true}
}

func (AskTool) Description() string {
	return "Ask the user a structured question (headless policy applies when no human is attached)."
}
