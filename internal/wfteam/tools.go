package wfteam

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// registerTools adds the team_task_* surface to the tool registry.
func registerTools(reg wfcore.ToolRegistrar, b *Board, d *Durable) error {
	pairs := []struct {
		name string
		tool wfcore.Tool
	}{
		{"team_task_create", createTool{b: b, d: d}},
		{"team_task_list", listTool{b: b, d: d}},
		{"team_task_update", updateTool{b: b, d: d}},
	}
	for _, p := range pairs {
		if err := reg.Register(p.name, p.tool); err != nil {
			return err
		}
	}
	return nil
}

type createTool struct {
	b *Board
	d *Durable
}

func (createTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
		"subject":{"type":"string"},
		"description":{"type":"string"},
		"blocked_by":{"type":"array","items":{"type":"string"}},
		"write_scopes":{"type":"array","items":{"type":"string"}}},
		"required":["subject"]}`)
}
func (createTool) ParallelSafety(json.RawMessage) wfcore.ParallelSafety { return wfcore.ParallelSafe }
func (createTool) RequiresCapability() wfcore.CapabilityMask            { return wfcore.CapFSWrite }
func (createTool) IsReadOnly() bool                                     { return false }
func (createTool) RequiresUserInteraction() bool                        { return false }
func (t createTool) Invoke(ctx context.Context, args json.RawMessage) (*wfcore.ToolResult, error) {
	var in struct {
		Subject     string   `json:"subject"`
		Description string   `json:"description"`
		BlockedBy   []string `json:"blocked_by"`
		WriteScopes []string `json:"write_scopes"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return nil, err
	}
	var task Task
	var err error
	if t.d != nil {
		task, err = t.d.Create(ctx, in.Subject, in.Description, in.BlockedBy, in.WriteScopes)
	} else {
		task, err = t.b.Create(in.Subject, in.Description, in.BlockedBy, in.WriteScopes)
	}
	if err != nil {
		return nil, err
	}
	body, _ := json.Marshal(task)
	return &wfcore.ToolResult{Content: string(body)}, nil
}

type listTool struct {
	b *Board
	d *Durable
}

func (listTool) Schema() json.RawMessage                              { return json.RawMessage(`{"type":"object","properties":{}}`) }
func (listTool) ParallelSafety(json.RawMessage) wfcore.ParallelSafety { return wfcore.ParallelSafe }
func (listTool) RequiresCapability() wfcore.CapabilityMask            { return 0 }
func (listTool) IsReadOnly() bool                                     { return true }
func (listTool) RequiresUserInteraction() bool                        { return false }
func (t listTool) Invoke(context.Context, json.RawMessage) (*wfcore.ToolResult, error) {
	if t.d != nil {
		t.d.Refresh()
	}
	body, _ := json.Marshal(t.b.List())
	return &wfcore.ToolResult{Content: string(body)}, nil
}

type updateTool struct {
	b *Board
	d *Durable
}

func (updateTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
		"id":{"type":"string"},
		"expected_revision":{"type":"integer"},
		"action":{"type":"string","enum":["claim","release","complete","reopen","edit","set_dependencies","reassign","delete"]},
		"to":{"type":"string"}},
		"required":["id","expected_revision","action"]}`)
}
func (updateTool) ParallelSafety(json.RawMessage) wfcore.ParallelSafety { return wfcore.ParallelSafe }
func (updateTool) RequiresCapability() wfcore.CapabilityMask            { return wfcore.CapFSWrite }
func (updateTool) IsReadOnly() bool                                     { return false }
func (updateTool) RequiresUserInteraction() bool                        { return false }
func (t updateTool) Invoke(ctx context.Context, args json.RawMessage) (*wfcore.ToolResult, error) {
	var in struct {
		ID       string `json:"id"`
		Expected uint64 `json:"expected_revision"`
		Action   string `json:"action"`
		To       string `json:"to"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return nil, err
	}
	act := Action{Kind: ActionKind(in.Action), To: in.To}
	var res Result
	var err error
	if t.d != nil {
		res, err = t.d.Update(ctx, "root", in.ID, in.Expected, act)
	} else {
		res, err = t.b.Update("root", in.ID, in.Expected, act)
	}
	if err != nil {
		return nil, err
	}
	body, _ := json.Marshal(res.Task)
	warnings := ""
	if len(res.Warnings) > 0 {
		warnings = fmt.Sprintf(" warnings=%v", res.Warnings)
	}
	return &wfcore.ToolResult{Content: string(body) + warnings}, nil
}

func (createTool) Description() string {
	return "Create a team task with optional dependencies and write scopes. Input: subject, description, blocked_by, write_scopes."
}
func (listTool) Description() string { return "List team tasks with their revision and status." }
func (updateTool) Description() string {
	return "Update a team task with compare-and-swap on its revision. Input: id, expected_revision and fields to change."
}
