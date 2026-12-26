package wfplan

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

const todoSchema = `{
  "type":"object",
  "properties":{
    "todos":{"type":"array","items":{"type":"object","properties":{"id":{"type":"string"},"content":{"type":"string"},"status":{"type":"string","enum":["pending","in_progress","done","completed"]}},"required":["id","content","status"]}},
    "merge":{"type":"boolean"}
  },
  "required":["todos"],"additionalProperties":false
}`

const enterSchema = `{"type":"object","properties":{"goal":{"type":"string"}},"required":["goal"],"additionalProperties":false}`
const emptySchema = `{"type":"object","properties":{},"additionalProperties":false}`

// PlanTools bundles the todo and plan tools.
type PlanTools struct {
	Gate     *Gate
	Todo     *TodoService
	PlanFile string
}

// TodoTool is the `todo` tool.
type TodoTool struct{ P *PlanTools }

func (t TodoTool) Schema() json.RawMessage { return json.RawMessage(todoSchema) }
func (TodoTool) ParallelSafety(json.RawMessage) wfcore.ParallelSafety {
	return wfcore.ParallelUnsafe
}
func (TodoTool) RequiresCapability() wfcore.CapabilityMask { return 0 }
func (TodoTool) IsReadOnly() bool                          { return true }
func (TodoTool) RequiresUserInteraction() bool             { return false }
func (t TodoTool) Invoke(_ context.Context, args json.RawMessage) (*wfcore.ToolResult, error) {
	var req struct {
		Todos []TodoItem `json:"todos"`
		Merge bool       `json:"merge"`
	}
	if err := json.Unmarshal(args, &req); err != nil {
		return planResult(wfcore.WF3001, err.Error()), nil
	}
	items, warning, err := t.P.Todo.Write(req.Todos, req.Merge)
	if err != nil {
		return planResult(wfcore.CodeOf(err), err.Error()), nil
	}
	var b []byte
	b, _ = json.MarshalIndent(items, "", "  ")
	text := string(b)
	if warning != "" {
		text += "\nwarning: " + warning
	}
	return &wfcore.ToolResult{Content: text}, nil
}

// EnterPlanModeTool is the `enter_plan_mode` tool.
type EnterPlanModeTool struct{ P *PlanTools }

func (t EnterPlanModeTool) Schema() json.RawMessage { return json.RawMessage(enterSchema) }
func (EnterPlanModeTool) ParallelSafety(json.RawMessage) wfcore.ParallelSafety {
	return wfcore.ParallelUnsafe
}
func (EnterPlanModeTool) RequiresCapability() wfcore.CapabilityMask { return 0 }
func (EnterPlanModeTool) IsReadOnly() bool                          { return true }
func (EnterPlanModeTool) RequiresUserInteraction() bool             { return false }
func (t EnterPlanModeTool) Invoke(_ context.Context, args json.RawMessage) (*wfcore.ToolResult, error) {
	var req struct {
		Goal string `json:"goal"`
	}
	if err := json.Unmarshal(args, &req); err != nil {
		return planResult(wfcore.WF3001, err.Error()), nil
	}
	if err := t.P.Gate.Enter(req.Goal); err != nil {
		return planResult(wfcore.CodeOf(err), err.Error()), nil
	}
	if err := os.MkdirAll(filepath.Dir(t.P.PlanFile), 0o755); err != nil {
		return planResult(wfcore.WF3603, err.Error()), nil
	}
	body := "# Plan\n\nStatus: planning\nGoal: " + req.Goal + "\n\n## Steps\n\n- [ ] ...\n"
	if err := os.WriteFile(t.P.PlanFile, []byte(body), 0o644); err != nil {
		return planResult(wfcore.WF3603, err.Error()), nil
	}
	return &wfcore.ToolResult{Content: "plan mode: planning\nplan file: " + t.P.PlanFile}, nil
}

// ExitPlanModeTool is the `exit_plan_mode` tool.
type ExitPlanModeTool struct{ P *PlanTools }

func (t ExitPlanModeTool) Schema() json.RawMessage { return json.RawMessage(emptySchema) }
func (ExitPlanModeTool) ParallelSafety(json.RawMessage) wfcore.ParallelSafety {
	return wfcore.ParallelUnsafe
}
func (ExitPlanModeTool) RequiresCapability() wfcore.CapabilityMask { return 0 }
func (ExitPlanModeTool) IsReadOnly() bool                          { return true }
func (ExitPlanModeTool) RequiresUserInteraction() bool             { return false }
func (t ExitPlanModeTool) Invoke(_ context.Context, _ json.RawMessage) (*wfcore.ToolResult, error) {
	if err := ValidatePlanFile(t.P.PlanFile); err != nil {
		return planResult(wfcore.CodeOf(err), err.Error()), nil
	}
	if err := t.P.Gate.Submit(); err != nil {
		return planResult(wfcore.CodeOf(err), err.Error()), nil
	}
	approved := false
	if t.P.Gate.AutoApprove() {
		if err := t.P.Gate.Approve(ApproveCLI); err != nil {
			return planResult(wfcore.CodeOf(err), err.Error()), nil
		}
		approved = true
	}
	if !approved {
		// No approval source is available, so the run ends here instead of
		// letting the model pretend it was approved.
		return &wfcore.ToolResult{
			Content:  fmt.Sprintf("%s: plan submitted and awaiting approval (state=%s)", wfcore.WF3604, t.P.Gate.State()),
			IsError:  true,
			StopTurn: wfcore.ExitPlanAwaitingApproval,
		}, nil
	}
	return &wfcore.ToolResult{Content: fmt.Sprintf("plan state=%s plan_approved=%v", t.P.Gate.State(), approved)}, nil
}

// PlanStatusTool reports the current plan state.
type PlanStatusTool struct{ P *PlanTools }

func (t PlanStatusTool) Schema() json.RawMessage { return json.RawMessage(emptySchema) }
func (PlanStatusTool) ParallelSafety(json.RawMessage) wfcore.ParallelSafety {
	return wfcore.ParallelSafe
}
func (PlanStatusTool) RequiresCapability() wfcore.CapabilityMask { return 0 }
func (PlanStatusTool) IsReadOnly() bool                          { return true }
func (PlanStatusTool) RequiresUserInteraction() bool             { return false }
func (t PlanStatusTool) Invoke(_ context.Context, _ json.RawMessage) (*wfcore.ToolResult, error) {
	return &wfcore.ToolResult{Content: "plan state=" + string(t.P.Gate.State())}, nil
}

func planResult(code wfcore.WFCode, msg string) *wfcore.ToolResult {
	if code == "" {
		code = wfcore.WF3601
	}
	return &wfcore.ToolResult{Content: string(code) + ": " + msg, IsError: true}
}

func (TodoTool) Description() string {
	return "Manage the task list. Input: items with content and status."
}

func (EnterPlanModeTool) Description() string {
	return "Enter plan mode to propose a plan before making changes."
}

func (ExitPlanModeTool) Description() string { return "Submit the current plan for approval." }

func (PlanStatusTool) Description() string { return "Show current plan mode status." }
